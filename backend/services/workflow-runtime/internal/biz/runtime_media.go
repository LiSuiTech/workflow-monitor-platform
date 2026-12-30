package biz

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"workflow-monitor-platform/pkg/contracts"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/engine"
	"workflow-monitor-platform/pkg/evidence"
	"workflow-monitor-platform/pkg/nodes/merge"
	"workflow-monitor-platform/pkg/ports"
)

func livePreviewDecodeFPS() float64 {
	if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("LIVE_PREVIEW_FPS")), 64); err == nil && v > 0 {
		return v
	}
	return 25.0
}

type RuntimeAdapters struct {
	Decoder         ports.VideoDecoder
	Inference       ports.InferService
	Annotator       ports.MergeAnnotator
	Pusher          ports.DataPusher
	ServerCollector ports.ServerCollector
	FaultCorrelator ports.FaultCorrelator
	Evidence        *evidence.Attacher
	OnError         func(error)
}

type instanceWorker struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func (uc *RuntimeUsecase) SetAdapters(adapters RuntimeAdapters) error {
	uc.workerMu.Lock()
	defer uc.workerMu.Unlock()
	if len(uc.workers) != 0 {
		return fmt.Errorf("cannot replace adapters while workflow workers are running")
	}
	uc.adapters = adapters
	return nil
}

func (uc *RuntimeUsecase) reportError(err error) {
	if err != nil && uc.adapters.OnError != nil {
		uc.adapters.OnError(err)
	}
}

func (uc *RuntimeUsecase) startWorkers(inst *domain.WorkflowInstance) error {
	if (uc.adapters.Decoder == nil || uc.adapters.Inference == nil) && uc.adapters.ServerCollector == nil {
		return nil
	}
	uc.stopWorkers(inst.ID)
	ctx, cancel := context.WithCancel(uc.workerCtx)
	worker := &instanceWorker{cancel: cancel}
	uc.workerMu.Lock()
	uc.workers[inst.ID] = worker
	uc.mergers[inst.ID] = merge.NewMerger(750*time.Millisecond, 256)
	uc.workerMu.Unlock()

	// 任何中途失败都要停掉已启动的 goroutine，并从 uc.workers 移除本次占位（不碰并发替换进去的新 worker）。
	failStart := func(err error) error {
		cancel()
		worker.wg.Wait()
		uc.workerMu.Lock()
		if uc.workers[inst.ID] == worker {
			delete(uc.workers, inst.ID)
			delete(uc.mergers, inst.ID)
		}
		uc.workerMu.Unlock()
		return err
	}

	started := 0
	if uc.adapters.Decoder != nil && uc.adapters.Inference != nil {
		videoNodes := append(engine.FindNodes(inst.GraphSnapshot, domain.NodeVideoIn), engine.FindNodes(inst.GraphSnapshot, domain.NodeInputSource)...)
		for _, node := range videoNodes {
			// input_source 也可能绑服务器；视频路径只处理 camera/drone
			var decodeFPS float64
			var streamURL string
			var paramDeviceID string
			if node.Type == domain.NodeVideoIn {
				params, err := engine.NodeParamsOf[domain.VideoInParams](node)
				if err != nil {
					return failStart(fmt.Errorf("video node %s params: %w", node.ID, err))
				}
				decodeFPS = params.DecodeFPS
				streamURL = params.StreamURL
				paramDeviceID = params.DeviceID
			} else {
				params, err := engine.NodeParamsOf[domain.InputSourceParams](node)
				if err != nil {
					params = domain.InputSourceParams{}
				}
				decodeFPS = params.DecodeFPS
			}
			deviceIDs, err := uc.resolveInputDevices(ctx, inst, node, paramDeviceID, nil)
			if err != nil {
				return failStart(err)
			}
			inferFPS := decodeFPS
			if inferFPS <= 0 {
				inferFPS = 15
			}
			// 预览流独立按 25 FPS 解码，不随识别抽帧帧率（decode_fps）降低，
			// 识别循环内部再按 inferInterval 抽帧送推理。
			previewFPS := livePreviewDecodeFPS()
			for _, deviceID := range deviceIDs {
				device, getErr := uc.store.GetDevice(ctx, deviceID)
				if getErr != nil {
					return failStart(fmt.Errorf("device %s: %w", deviceID, getErr))
				}
				if device.Type == domain.DeviceServer {
					continue // 服务器由 server workers 处理
				}
				urls := []string{}
				if streamURL != "" {
					urls = append(urls, streamURL)
				} else {
					for _, ch := range device.Channels {
						if ch.Enabled && ch.SourceType == "video" && ch.Address != "" {
							urls = append(urls, ch.Address)
						}
					}
					if len(urls) == 0 && device.StreamURL != "" {
						urls = append(urls, device.StreamURL)
					}
				}
				if len(urls) == 0 {
					return failStart(fmt.Errorf("input node %s device %s missing stream URL", node.ID, deviceID))
				}
				url := urls[0]
				handle, err := uc.adapters.Decoder.EnsureStream(ctx, deviceID, url, previewFPS)
				if err != nil {
					return failStart(fmt.Errorf("ensure stream for %s: %w", deviceID, err))
				}
				frames, err := uc.adapters.Decoder.SubscribeFrames(ctx, handle)
				if err != nil {
					_ = uc.adapters.Decoder.CloseStream(context.Background(), handle)
					return failStart(err)
				}
				started++
				inferCh := make(chan ports.FrameMeta, 1)
				worker.wg.Add(2)
				go func(deviceID string, inferCh <-chan ports.FrameMeta) {
					defer worker.wg.Done()
					for {
						select {
						case <-ctx.Done():
							return
						case frame, ok := <-inferCh:
							if !ok {
								return
							}
							_, err := uc.ProcessVideoFrame(ctx, inst.ID, deviceID, frame)
							uc.reportError(err)
						}
					}
				}(deviceID, inferCh)
				go func(deviceID, handle string, frames <-chan ports.FrameMeta, inferFPS float64) {
					defer worker.wg.Done()
					defer close(inferCh)
					defer uc.adapters.Decoder.CloseStream(context.Background(), handle)
					var inferInterval time.Duration
					if inferFPS > 0 {
						inferInterval = time.Duration(float64(time.Second) / inferFPS)
					}
					var lastInfer time.Time
					for {
						select {
						case <-ctx.Done():
							return
						case frame, ok := <-frames:
							if !ok {
								return
							}
							uc.rememberPreviewFrame(inst, deviceID, frame)
							now := time.Now()
							if inferInterval == 0 || lastInfer.IsZero() || now.Sub(lastInfer) >= inferInterval {
								lastInfer = now
								select {
								case inferCh <- frame:
								default:
									select {
									case <-inferCh:
									default:
									}
									select {
									case inferCh <- frame:
									default:
									}
								}
							}
						}
					}
				}(deviceID, handle, frames, inferFPS)
			}
		}
	}
	serverStarted, err := uc.startServerWorkers(ctx, worker, inst)
	if err != nil {
		return failStart(err)
	}
	started += serverStarted
	if started == 0 {
		return failStart(fmt.Errorf("no enabled input workers started"))
	}
	return nil
}

func (uc *RuntimeUsecase) stopWorkers(instanceID string) {
	uc.workerMu.Lock()
	worker := uc.workers[instanceID]
	delete(uc.workers, instanceID)
	delete(uc.mergers, instanceID)
	uc.workerMu.Unlock()
	if worker != nil {
		worker.cancel()
		worker.wg.Wait()
		uc.resetLiveSync(instanceID)
	}
	engine.ClearVLMInstanceState(instanceID)
	// The instance is no longer receiving frames: finish alarm clips that are
	// still waiting for video_after_sec of later frames with what arrived.
	if uc.adapters.Evidence != nil {
		uc.adapters.Evidence.FlushInstance(instanceID)
	}
}

func (uc *RuntimeUsecase) Close() {
	uc.workerMu.Lock()
	ids := make([]string, 0, len(uc.workers))
	for id := range uc.workers {
		ids = append(ids, id)
	}
	uc.workerMu.Unlock()
	for _, id := range ids {
		uc.stopWorkers(id)
	}
	uc.cancel()
	if uc.adapters.Evidence != nil {
		uc.adapters.Evidence.Close()
	}
}

func (uc *RuntimeUsecase) reloadLock(instanceID string) *sync.Mutex {
	uc.workerMu.Lock()
	defer uc.workerMu.Unlock()
	lock := uc.reloadLocks[instanceID]
	if lock == nil {
		lock = &sync.Mutex{}
		uc.reloadLocks[instanceID] = lock
	}
	return lock
}

func (uc *RuntimeUsecase) frameLock(instanceID string) *sync.Mutex {
	uc.workerMu.Lock()
	defer uc.workerMu.Unlock()
	lock := uc.frameLocks[instanceID]
	if lock == nil {
		lock = &sync.Mutex{}
		uc.frameLocks[instanceID] = lock
	}
	return lock
}

type inferOutcome struct {
	request    ports.InferRequest
	detections []domain.Detection
	err        error
}

// ProcessVideoFrame is the single real-video path into the existing RuleGo
// scheduler. Tests use the same path as decoder workers; no alarm shortcut is
// exposed by the inference or push adapters.
func (uc *RuntimeUsecase) ProcessVideoFrame(ctx context.Context, instanceID, deviceID string, meta ports.FrameMeta) (domain.FrameResult, error) {
	lock := uc.frameLock(instanceID)
	lock.Lock()
	defer lock.Unlock()
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return domain.FrameResult{}, err
	}
	if uc.adapters.Inference == nil {
		return domain.FrameResult{}, fmt.Errorf("inference adapter is not configured")
	}
	frameRef, err := ports.FrameRefFromMeta(meta, inst.WorkflowID, uint64(inst.WorkflowVer))
	if err != nil {
		return domain.FrameResult{}, err
	}
	uc.observeEvidenceFrame(inst, meta)
	algorithms, defaults, algorithmDefaults, modelDefaults, labelMaps, aerial, err := uc.inferConfigSnapshot(ctx, inst, deviceID)
	if err != nil {
		return domain.FrameResult{}, err
	}
	algorithmMap := make(map[string]domain.Algorithm, len(algorithms))
	for _, algorithm := range algorithms {
		algorithmMap[algorithm.ID] = algorithm
	}
	plans := uc.processor.BuildInferPlan(inst, algorithmMap)
	if err := validateInferPlans(plans); err != nil {
		return domain.FrameResult{}, err
	}
	for i := range plans {
		geometry := meta.Geometry
		plans[i].AerialTiles = aerial
		plans[i].LabelMapping = labelMaps[plans[i].ModelID]
		plans[i].WorkflowID = inst.WorkflowID
		plans[i].WorkflowVersion = uint64(inst.WorkflowVer)
		plans[i].StreamID = meta.StreamID
		plans[i].FrameID = meta.FrameID
		plans[i].TimestampMs = meta.TimestampMs
		plans[i].Width = meta.Width
		plans[i].Height = meta.Height
		plans[i].RGB = meta.RGB
		plans[i].Geometry = &geometry
	}

	merged, raw, inferErr := uc.inferAndMerge(ctx, frameRef, plans, uc.mergerForInstance(inst.ID))
	if len(engine.FindNodes(inst.GraphSnapshot, domain.NodeVLMVerify)) > 0 {
		engine.SetVLMFrameImage(inst.ID, deviceID, meta.RGB, meta.Width, meta.Height)
	}
	res, err := uc.scheduler.Process(engine.ProcessFrameInput{
		Instance: inst, DeviceID: deviceID, FrameID: meta.FrameID,
		Timestamp: ports.TimeFromUnixMilli(meta.TimestampMs), FrameWidth: meta.Width, FrameHeight: meta.Height,
		FrameDisplayMode: frameDisplayMode(meta), RawDetections: raw, DefaultThresholds: defaults,
		AlgorithmDefaults: algorithmDefaults, ModelDefaults: modelDefaults,
	})
	if err != nil {
		return res, err
	}
	res.Degraded = merged.Degraded
	res.AlgorithmFailures = merged.Failures

	var postErr error
	if nodes := engine.FindNodes(inst.GraphSnapshot, domain.NodeAnnotatedStream); len(nodes) > 0 {
		if uc.adapters.Annotator == nil {
			if uc.adapters.OnError != nil {
				uc.adapters.OnError(fmt.Errorf("annotated stream node present but annotator is not configured"))
			}
		} else {
			node := nodes[0]
			draw := true
			if v, ok := node.Params["draw_box"].(bool); ok {
				draw = v
			}
			outMeta := meta
			if stream, ok := node.Params["output_stream"].(string); ok && strings.TrimSpace(stream) != "" {
				outMeta.StreamID = strings.TrimSpace(stream)
			}
			if err := uc.adapters.Annotator.Publish(ctx, outMeta, res.Detections, draw); err != nil {
				postErr = errors.Join(postErr, fmt.Errorf("publish annotated frame: %w", err))
			}
		}
	}
	if err := uc.saveAndPushAlarms(ctx, inst, res.Alarms, res.Detections, &meta); err != nil {
		postErr = errors.Join(postErr, err)
	}
	uc.rememberLiveFrame(inst, deviceID, meta, res)
	return res, errors.Join(inferErr, postErr)
}

func (uc *RuntimeUsecase) inferConfigSnapshot(ctx context.Context, inst *domain.WorkflowInstance, deviceID string) ([]domain.Algorithm, map[string]float64, map[string]map[string]float64, map[string]map[string]float64, map[string]map[string]string, bool, error) {
	key := inst.ID + "\x00" + deviceID + "\x00" + inst.WorkflowID
	uc.cfgCacheMu.Lock()
	if !uc.cfgCacheAt.IsZero() && time.Since(uc.cfgCacheAt) < 2*time.Second && uc.cfgCacheKey == key {
		algs, defs, ad, md, lm, ae := uc.cachedAlgorithms, uc.cachedDefaults, uc.cachedAlgDef, uc.cachedModelDef, uc.cachedLabelMaps, uc.cachedAerial
		uc.cfgCacheMu.Unlock()
		return algs, defs, ad, md, lm, ae, nil
	}
	uc.cfgCacheMu.Unlock()

	algorithms, err := uc.store.ListAlgorithms(ctx)
	if err != nil {
		return nil, nil, nil, nil, nil, false, err
	}
	models, err := uc.store.ListModels(ctx)
	if err != nil {
		return nil, nil, nil, nil, nil, false, err
	}
	defaults := map[string]float64{}
	algorithmDefaults := map[string]map[string]float64{}
	for _, algorithm := range algorithms {
		for label, value := range algorithm.DefaultThresholds {
			defaults[label] = value
		}
		if len(algorithm.DefaultThresholds) > 0 {
			algorithmDefaults[algorithm.ID] = copyThresholds(algorithm.DefaultThresholds)
		}
	}
	modelDefaults := map[string]map[string]float64{}
	labelMaps := map[string]map[string]string{}
	for _, model := range models {
		if len(model.DefaultThresholds) > 0 {
			modelDefaults[model.ID] = copyThresholds(model.DefaultThresholds)
			for label, value := range model.DefaultThresholds {
				if _, exists := defaults[label]; !exists {
					defaults[label] = value
				}
			}
		}
		if len(model.LabelMapping) > 0 {
			lm := make(map[string]string, len(model.LabelMapping))
			for k, v := range model.LabelMapping {
				lm[k] = v
			}
			labelMaps[model.ID] = lm
		}
	}
	aerial := uc.aerialTileScene(ctx, inst, deviceID) && tileInferAllowedForGraph(inst.GraphSnapshot)

	uc.cfgCacheMu.Lock()
	uc.cachedAlgorithms = algorithms
	uc.cachedDefaults = defaults
	uc.cachedAlgDef = algorithmDefaults
	uc.cachedModelDef = modelDefaults
	uc.cachedLabelMaps = labelMaps
	uc.cachedAerial = aerial
	uc.cfgCacheKey = key
	uc.cfgCacheAt = time.Now()
	uc.cfgCacheMu.Unlock()
	return algorithms, defaults, algorithmDefaults, modelDefaults, labelMaps, aerial, nil
}

func tileInferAllowedForGraph(graph domain.WorkflowGraph) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("AERIAL_TILES"))) {
	case "off", "0", "false":
		return false
	case "on", "1", "true":
		return true
	}
	for _, n := range engine.FindNodes(graph, domain.NodeLabelDetect) {
		if p, err := engine.NodeParamsOf[domain.LabelDetectParams](n); err == nil && p.TileInfer {
			return true
		}
	}
	return false
}

func copyThresholds(in map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func validateInferPlans(plans []ports.InferRequest) error {
	algorithmModels := map[string]string{}
	for _, plan := range plans {
		ids := plan.AlgorithmIDs
		if len(ids) == 0 {
			ids = []string{plan.ModelID}
		}
		for _, id := range ids {
			if previous, exists := algorithmModels[id]; exists && previous != plan.ModelID {
				return fmt.Errorf("algorithm %s is bound to multiple models (%s, %s) in one frame; use distinct algorithm IDs", id, previous, plan.ModelID)
			}
			algorithmModels[id] = plan.ModelID
		}
	}
	return nil
}

func (uc *RuntimeUsecase) inferAndMerge(ctx context.Context, frame contracts.FrameRef, plans []ports.InferRequest, merger *merge.Merger) (merge.MergedFrame, []domain.Detection, error) {
	if len(plans) == 0 {
		return merge.MergedFrame{}, nil, nil
	}
	outcomes := make(chan inferOutcome, len(plans))
	var wg sync.WaitGroup
	for _, plan := range plans {
		plan := plan
		wg.Add(1)
		go func() {
			defer wg.Done()
			detections, err := uc.inferPlan(ctx, plan)
			outcomes <- inferOutcome{request: plan, detections: detections, err: err}
		}()
	}
	wg.Wait()
	close(outcomes)

	expectedSet := map[string]struct{}{}
	for _, plan := range plans {
		ids := plan.AlgorithmIDs
		if len(ids) == 0 {
			ids = []string{plan.ModelID}
		}
		for _, id := range ids {
			expectedSet[id] = struct{}{}
		}
	}
	expected := make([]string, 0, len(expectedSet))
	for id := range expectedSet {
		expected = append(expected, id)
	}
	sort.Strings(expected)

	var merged merge.MergedFrame
	var ready bool
	var allErr error
	for outcome := range outcomes {
		ids := outcome.request.AlgorithmIDs
		if len(ids) == 0 {
			ids = []string{outcome.request.ModelID}
		}
		for _, algorithmID := range ids {
			failure := ""
			if outcome.err != nil {
				failure = outcome.err.Error()
				allErr = errors.Join(allErr, outcome.err)
			}
			result := merge.AlgorithmResult{Frame: frame, AlgorithmID: algorithmID, ModelID: outcome.request.ModelID, Detections: outcome.detections, Failure: failure}
			var err error
			merged, ready, err = merger.Add(result, expected)
			if err != nil {
				return merge.MergedFrame{}, nil, err
			}
		}
	}
	if !ready {
		return merge.MergedFrame{}, nil, fmt.Errorf("merged frame %s was not completed", frame.Key())
	}
	return merged, merged.Detections, allErr
}

func (uc *RuntimeUsecase) mergerForInstance(instanceID string) *merge.Merger {
	uc.workerMu.Lock()
	defer uc.workerMu.Unlock()
	merger := uc.mergers[instanceID]
	if merger == nil {
		merger = merge.NewMerger(750*time.Millisecond, 256)
		uc.mergers[instanceID] = merger
	}
	return merger
}

func (uc *RuntimeUsecase) thresholdMaps(ctx context.Context) (map[string]map[string]float64, map[string]map[string]float64) {
	algorithmDefaults := map[string]map[string]float64{}
	modelDefaults := map[string]map[string]float64{}
	if algorithms, err := uc.store.ListAlgorithms(ctx); err == nil {
		for _, algorithm := range algorithms {
			if len(algorithm.DefaultThresholds) == 0 {
				continue
			}
			cp := map[string]float64{}
			for k, v := range algorithm.DefaultThresholds {
				cp[k] = v
			}
			algorithmDefaults[algorithm.ID] = cp
		}
	}
	if models, err := uc.store.ListModels(ctx); err == nil {
		for _, model := range models {
			if len(model.DefaultThresholds) == 0 {
				continue
			}
			cp := map[string]float64{}
			for k, v := range model.DefaultThresholds {
				cp[k] = v
			}
			modelDefaults[model.ID] = cp
		}
	}
	return algorithmDefaults, modelDefaults
}

func (uc *RuntimeUsecase) defaultThresholds(ctx context.Context) (map[string]float64, error) {
	defaults := map[string]float64{}
	algorithms, err := uc.store.ListAlgorithms(ctx)
	if err != nil {
		return nil, err
	}
	for _, algorithm := range algorithms {
		for label, value := range algorithm.DefaultThresholds {
			defaults[label] = value
		}
	}
	models, err := uc.store.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	for _, model := range models {
		for label, value := range model.DefaultThresholds {
			if _, exists := defaults[label]; !exists {
				defaults[label] = value
			}
		}
	}
	return defaults, nil
}

func (uc *RuntimeUsecase) observeEvidenceFrame(inst *domain.WorkflowInstance, meta ports.FrameMeta) {
	if uc.adapters.Evidence == nil {
		return
	}
	before, after := 3, 2
	for _, node := range engine.FindNodes(inst.GraphSnapshot, domain.NodeDataPush) {
		params, err := engine.NodeParamsOf[domain.DataPushParams](node)
		if err != nil {
			continue
		}
		if params.VideoBeforeSec > before {
			before = params.VideoBeforeSec
		}
		if params.VideoAfterSec > after {
			after = params.VideoAfterSec
		}
	}
	uc.adapters.Evidence.ObserveFrame(meta, before, after, evidenceDecodeFPS(inst.GraphSnapshot))
}

func evidenceDecodeFPS(graph domain.WorkflowGraph) float64 {
	for _, node := range engine.FindNodes(graph, domain.NodeVideoIn) {
		if params, err := engine.NodeParamsOf[domain.VideoInParams](node); err == nil && params.DecodeFPS > 0 {
			return params.DecodeFPS
		}
	}
	for _, node := range engine.FindNodes(graph, domain.NodeInputSource) {
		if params, err := engine.NodeParamsOf[domain.InputSourceParams](node); err == nil && params.DecodeFPS > 0 {
			return params.DecodeFPS
		}
	}
	return 15.0
}

func copyEvidenceMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (uc *RuntimeUsecase) saveAndPushAlarms(ctx context.Context, inst *domain.WorkflowInstance, alarms []domain.AlarmEvent, detections []domain.Detection, meta *ports.FrameMeta) error {
	var allErr error
	for i := range alarms {
		alarm := alarms[i]
		if alarm.Evidence == nil {
			alarm.Evidence = map[string]any{}
		}
		if meta != nil {
			alarm.Evidence["frame_id"] = meta.FrameID
			alarm.Evidence["stream_id"] = meta.StreamID
			alarm.Evidence["timestamp_ms"] = meta.TimestampMs
			alarm.Evidence["geometry"] = meta.Geometry
		}
		baseEvidence := copyEvidenceMap(alarm.Evidence)
		pushNodes := engine.FindNodes(inst.GraphSnapshot, domain.NodeDataPush)
		fps := evidenceDecodeFPS(inst.GraphSnapshot)
		var pushParams domain.DataPushParams
		if len(pushNodes) > 0 {
			if p, err := engine.NodeParamsOf[domain.DataPushParams](pushNodes[0]); err == nil {
				pushParams = p
			}
		}
		if uc.adapters.Evidence != nil {
			fields, err := uc.adapters.Evidence.Attach(ctx, evidence.AttachInput{
				Alarm: alarm, Meta: meta, Detections: detections, Push: pushParams, FPS: fps,
			})
			if err != nil {
				allErr = errors.Join(allErr, fmt.Errorf("evidence attach: %w", err))
			}
			for k, v := range fields {
				alarm.Evidence[k] = v
			}
		}
		if err := uc.store.SaveAlarm(ctx, &alarm); err != nil {
			allErr = errors.Join(allErr, err)
			continue
		}
		// 持久化告警记录：补全检测目标列表与抓拍图对象。
		if rs := uc.alarmRecords(); rs != nil {
			_ = rs.SaveAlarmRecord(ctx, &alarm, detections)
		}
		if uc.adapters.Pusher == nil {
			reason := "推送组件未启用，仅记录告警"
			if len(pushNodes) == 0 {
				reason = "流程未配置数据推送节点，仅记录告警"
			}
			uc.recordAlarmPush(ctx, alarm.ID, "", PushStatusRecorded, reason)
			continue
		}
		if len(pushNodes) == 0 {
			uc.recordAlarmPush(ctx, alarm.ID, "", PushStatusRecorded, "流程未配置数据推送节点，仅记录告警")
		}
		pushStatus, pushTarget, pushError := "", "", ""
		for nodeIdx, node := range pushNodes {
			params, err := engine.NodeParamsOf[domain.DataPushParams](node)
			if err != nil {
				allErr = errors.Join(allErr, err)
				pushStatus, pushError = PushStatusFailed, err.Error()
				continue
			}
			pushAlarm := alarm
			if nodeIdx > 0 {
				// 多个推送节点时，各节点按自己的录像秒数/内容配置生成证据参数。
				pushAlarm.Evidence = copyEvidenceMap(baseEvidence)
				if uc.adapters.Evidence != nil {
					fields, aerr := uc.adapters.Evidence.Attach(ctx, evidence.AttachInput{
						Alarm: pushAlarm, Meta: meta, Detections: detections, Push: params, FPS: fps,
					})
					if aerr != nil {
						allErr = errors.Join(allErr, fmt.Errorf("evidence attach: %w", aerr))
					}
					for k, v := range fields {
						pushAlarm.Evidence[k] = v
					}
				}
			}
			targetID, _ := node.Params["push_target_id"].(string)
			targetName := ""
			if strings.TrimSpace(targetID) != "" {
				if t, terr := uc.store.GetPushTarget(ctx, strings.TrimSpace(targetID)); terr == nil && t != nil {
					targetName = t.Name
				}
			}
			if err := uc.resolvePushTarget(ctx, node, &params); err != nil {
				pushAlarm.Evidence["push_error"] = err.Error()
				if pushStatus != PushStatusPushed {
					pushError = err.Error()
					pushTarget = pushTargetLabel(targetName, params.Endpoint)
					if isPushSkippedReason(pushError) {
						// 未配置/未选择/已停用/不存在等跳过场景只记录 skipped，不使整帧推理报错。
						pushStatus = PushStatusSkipped
					} else {
						pushStatus = PushStatusFailed
						allErr = errors.Join(allErr, fmt.Errorf("data push node %s: %w", node.ID, err))
					}
				}
				continue
			}
			label := pushTargetLabel(targetName, params.Endpoint)
			if err := uc.adapters.Pusher.Push(ctx, pushAlarm, params); err != nil {
				pushAlarm.Evidence["push_error"] = err.Error()
				allErr = errors.Join(allErr, fmt.Errorf("data push node %s: %w", node.ID, err))
				if pushStatus != PushStatusPushed {
					pushStatus, pushTarget, pushError = PushStatusFailed, label, err.Error()
				}
				continue
			}
			pushStatus, pushTarget, pushError = PushStatusPushed, label, ""
		}
		if pushStatus != "" {
			uc.recordAlarmPush(ctx, alarm.ID, pushTarget, pushStatus, pushError)
		}
	}
	return allErr
}

// frameDisplayMode 只在解码确实改变了画面尺寸时，把几何信息里的适配方式交给 N5。
// 解码器保留原始宽高时，DisplayMode 只是默认的 letterbox，不能据此改写开框映射。
func frameDisplayMode(meta ports.FrameMeta) domain.DisplayMode {
	g := meta.Geometry
	if g.SourceWidth <= 0 || g.SourceHeight <= 0 {
		return ""
	}
	if g.SourceWidth == meta.Width && g.SourceHeight == meta.Height {
		return ""
	}
	return domain.DisplayMode(g.DisplayMode)
}

// resolveInputDevices 解析输入节点对应的设备：实例启动时选定的 device_ids 优先（同一流程绑定多台设备时，
// 每个实例只处理自己选定的设备）；实例没有设备时再看绑定表，其次节点参数里的旧 device_id。
func (uc *RuntimeUsecase) resolveInputDevices(ctx context.Context, inst *domain.WorkflowInstance, node domain.WorkflowNode, paramDeviceID string, paramDeviceIDs []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(inst.DeviceIDs) > 0 {
		for _, id := range inst.DeviceIDs {
			add(id)
		}
		return out, nil
	}
	bindings, err := uc.store.ListWorkflowBindings(ctx, inst.WorkflowID)
	if err == nil {
		for _, b := range bindings {
			if !b.Enabled {
				continue
			}
			if b.NodeID == "" || b.NodeID == node.ID {
				add(b.DeviceID)
			}
		}
	}
	add(paramDeviceID)
	for _, id := range paramDeviceIDs {
		add(id)
	}
	if len(out) == 0 {
		for _, id := range inst.DeviceIDs {
			add(id)
		}
	}
	return out, nil
}

func (uc *RuntimeUsecase) resolvePushTarget(ctx context.Context, node domain.WorkflowNode, params *domain.DataPushParams) error {
	id, _ := node.Params["push_target_id"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		// 未选推送地址库中的地址时，回退使用节点参数里的 endpoint。
		endpoint := strings.TrimSpace(params.Endpoint)
		if endpoint == "" {
			return fmt.Errorf("未选择推送地址")
		}
		params.Endpoint = endpoint
		return nil
	}
	target, err := uc.store.GetPushTarget(ctx, id)
	if err != nil || target == nil {
		return fmt.Errorf("推送地址不存在或已删除: %s", id)
	}
	if !target.Enabled {
		return fmt.Errorf("推送地址已停用: %s", target.Name)
	}
	if strings.TrimSpace(target.Address) == "" {
		return fmt.Errorf("推送地址为空: %s", target.Name)
	}
	params.Endpoint = target.Address
	return nil
}
