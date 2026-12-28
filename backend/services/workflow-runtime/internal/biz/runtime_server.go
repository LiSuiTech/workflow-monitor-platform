package biz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/adapters/kimi"
	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/engine"
	"workflow-monitor-platform/pkg/ports"
)

func (uc *RuntimeUsecase) startServerWorkers(ctx context.Context, worker *instanceWorker, inst *domain.WorkflowInstance) (int, error) {
	if uc.adapters.ServerCollector == nil {
		return 0, nil
	}
	started := 0
	nodes := append(engine.FindNodes(inst.GraphSnapshot, domain.NodeLogMetricIn), engine.FindNodes(inst.GraphSnapshot, domain.NodeInputSource)...)
	for _, node := range nodes {
		var paramDeviceID string
		var paramDeviceIDs []string
		var items []string
		var intervalMs int
		if node.Type == domain.NodeLogMetricIn {
			params, err := engine.NodeParamsOf[domain.LogMetricInParams](node)
			if err != nil {
				return started, fmt.Errorf("server input node %s params: %w", node.ID, err)
			}
			paramDeviceID = params.DeviceID
			paramDeviceIDs = append([]string(nil), params.DeviceIDs...)
			items = append([]string(nil), params.Items...)
			intervalMs = params.CollectIntervalMs
		} else {
			params, _ := engine.NodeParamsOf[domain.InputSourceParams](node)
			items = append([]string(nil), params.Items...)
			intervalMs = params.CollectIntervalMs
		}
		items = mergeCollectItems(node, items)
		items = mergeMetricDetectItems(inst.GraphSnapshot, items)
		deviceIDs, err := uc.resolveInputDevices(ctx, inst, node, paramDeviceID, paramDeviceIDs)
		if err != nil {
			return started, err
		}
		filtered := make([]string, 0, len(deviceIDs))
		for _, id := range deviceIDs {
			d, e := uc.store.GetDevice(ctx, id)
			if e != nil {
				return started, fmt.Errorf("device %s: %w", id, e)
			}
			if d.Type == domain.DeviceServer {
				filtered = append(filtered, id)
			}
		}
		deviceIDs = filtered
		if node.Type == domain.NodeLogMetricIn && len(deviceIDs) == 0 {
			return started, fmt.Errorf("server input node %s requires at least one device", node.ID)
		}
		if len(deviceIDs) == 0 {
			if toStrParam(node.Params["source_kind"]) == "log_collect" && strings.TrimSpace(toStrParam(node.Params["log_path"])) != "" {
				deviceIDs = []string{""}
			} else {
				continue
			}
		}
		interval := time.Duration(intervalMs) * time.Millisecond
		if interval <= 0 {
			interval = 5 * time.Second
		}
		for _, deviceID := range deviceIDs {
			if deviceID == "" && toStrParam(node.Params["source_kind"]) != "log_collect" {
				return started, fmt.Errorf("server input node %s contains an empty device", node.ID)
			}
			req := kimi.ServerCollectRequestFromParams(node.Params, items)
			if pre, ok := uc.adapters.ServerCollector.(interface {
				PreflightRequest(context.Context, string, kimi.ServerCollectRequest) error
			}); ok {
				if err := pre.PreflightRequest(ctx, deviceID, req); err != nil {
					return started, err
				}
			} else if pre, ok := uc.adapters.ServerCollector.(interface {
				Preflight(context.Context, string) error
			}); ok && req.SourceKind != "log_collect" {
				if err := pre.Preflight(ctx, deviceID); err != nil {
					return started, err
				}
			}
			started++
			worker.wg.Add(1)
			go func(deviceID string, req kimi.ServerCollectRequest, interval time.Duration) {
				defer worker.wg.Done()
				ticker := time.NewTicker(interval)
				defer ticker.Stop()
				for {
					uc.collectAndProcessServerRequest(ctx, inst.ID, deviceID, req)
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
				}
			}(deviceID, req, interval)
		}
	}
	return started, nil
}

func (uc *RuntimeUsecase) collectAndProcessServer(ctx context.Context, instanceID, deviceID string, items []string) {
	uc.collectAndProcessServerRequest(ctx, instanceID, deviceID, kimi.ServerCollectRequest{Items: items, SourceKind: "prometheus"})
}

func (uc *RuntimeUsecase) collectAndProcessServerRequest(ctx context.Context, instanceID, deviceID string, req kimi.ServerCollectRequest) {
	var sample map[string]any
	var err error
	if c, ok := uc.adapters.ServerCollector.(interface {
		CollectWithRequest(context.Context, string, kimi.ServerCollectRequest) (map[string]any, error)
	}); ok {
		sample, err = c.CollectWithRequest(ctx, deviceID, req)
	} else {
		sample, err = uc.adapters.ServerCollector.Collect(ctx, deviceID, req.Items)
	}
	if err != nil {
		if ctx.Err() == nil {
			uc.reportError(fmt.Errorf("collect server %s: %w", deviceID, err))
		}
		return
	}
	_, _, err = uc.ProcessServerSample(ctx, instanceID, deviceID, sample)
	uc.reportError(err)
}

// ProcessServerSample evaluates one collected sample through the same RuleGo
// threshold, monitor-scope and alarm-gate chain used by video frames.
func (uc *RuntimeUsecase) ProcessServerSample(ctx context.Context, instanceID, deviceID string, sample map[string]any) (domain.FrameResult, []ports.FaultGroup, error) {
	lock := uc.frameLock(instanceID)
	lock.Lock()
	defer lock.Unlock()
	inst, err := uc.mustRunning(ctx, instanceID)
	if err != nil {
		return domain.FrameResult{}, nil, err
	}
	if uc.adapters.ServerCollector == nil {
		return domain.FrameResult{}, nil, fmt.Errorf("server collector adapter is not configured")
	}
	metricThresholds, err := serverMetricThresholds(inst.GraphSnapshot)
	if err != nil {
		return domain.FrameResult{}, nil, err
	}
	detections, err := uc.adapters.ServerCollector.Evaluate(ctx, deviceID, sample, metricThresholds)
	if err != nil {
		return domain.FrameResult{}, nil, err
	}
	defaults, err := uc.defaultThresholds(ctx)
	if err != nil {
		return domain.FrameResult{}, nil, err
	}
	now := time.Now().UTC()
	res, err := uc.scheduler.Process(engine.ProcessFrameInput{
		Instance: inst, DeviceID: deviceID, FrameID: uuid.NewString(), Timestamp: now,
		RawDetections: detections, DefaultThresholds: defaults,
		Metadata: serverSampleMetadata(deviceID, sample),
	})
	if err != nil {
		return res, nil, err
	}
	postErr := uc.saveAndPushAlarms(ctx, inst, res.Alarms, res.Detections, nil)
	groups, correlateErr := uc.correlateServerAlarms(ctx, inst, res.Alarms, now)
	return res, groups, errors.Join(postErr, correlateErr)
}

// serverMetricThresholds 读取服务器指标判断规则。
// 旧 threshold 节点和没有 direction 的检测节点保持原行为：高于阈值算异常。
// 指标检测节点可在 per_label.<采集项>.direction 写 below / above。
func serverMetricThresholds(graph domain.WorkflowGraph) (map[string]domain.MetricRule, error) {
	thresholds := map[string]domain.MetricRule{}
	for _, node := range engine.FindNodes(graph, domain.NodeThreshold) {
		params, err := engine.NodeParamsOf[domain.ThresholdParams](node)
		if err != nil {
			return nil, fmt.Errorf("threshold node %s params: %w", node.ID, err)
		}
		for label, config := range params.PerLabel {
			thresholds[label] = domain.MetricRule{Threshold: config.Threshold, Direction: config.Direction}
		}
	}
	for _, node := range engine.FindNodes(graph, domain.NodeLabelDetect) {
		params, err := engine.NodeParamsOf[domain.LabelDetectParams](node)
		if err != nil {
			continue
		}
		for label, config := range params.PerLabel {
			if _, ok := thresholds[label]; !ok {
				thresholds[label] = domain.MetricRule{Threshold: config.Threshold, Direction: config.Direction}
			}
		}
	}
	return thresholds, nil
}

func (uc *RuntimeUsecase) correlateServerAlarms(ctx context.Context, inst *domain.WorkflowInstance, current []domain.AlarmEvent, now time.Time) ([]ports.FaultGroup, error) {
	if uc.adapters.FaultCorrelator == nil || len(current) == 0 {
		return nil, nil
	}
	currentIDs := make(map[string]struct{}, len(current))
	for _, event := range current {
		currentIDs[event.ID] = struct{}{}
	}
	recent, err := uc.store.ListAlarms(ctx, inst.ID, 1000)
	if err != nil {
		return nil, err
	}
	window, useDeps, ok := engine.ResolveFaultCorrelate(inst.GraphSnapshot)
	if !ok {
		return nil, nil
	}
	cutoff := now.Add(-time.Duration(window) * time.Second)
	events := make([]domain.AlarmEvent, 0, len(recent))
	for _, event := range recent {
		if !event.CreatedAt.Before(cutoff) && !event.CreatedAt.After(now.Add(5*time.Second)) {
			events = append(events, event)
		}
	}
	correlated, err := uc.adapters.FaultCorrelator.Correlate(ctx, window, useDeps, events)
	if err != nil {
		return nil, fmt.Errorf("fault correlate: %w", err)
	}
	var groups []ports.FaultGroup
	for _, group := range correlated {
		for _, event := range group.Events {
			if _, ok := currentIDs[event.ID]; ok {
				groups = append(groups, group)
				break
			}
		}
	}
	return groups, nil
}

// mergeMetricDetectItems 把指标检测节点里配置了阈值的采集项并入采集列表，
// 否则输入源没有勾选的指标不会被采集，指标检测也就判断不到它。
// 只合并 Prometheus 指标名形式的键，视频标签（如「人」）不会被当成采集项。
func mergeMetricDetectItems(graph domain.WorkflowGraph, items []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	nodes := append(engine.FindNodes(graph, domain.NodeLabelDetect), engine.FindNodes(graph, domain.NodeThreshold)...)
	for _, node := range nodes {
		raw, ok := node.Params["per_label"].(map[string]any)
		if !ok {
			continue
		}
		labels := make([]string, 0, len(raw))
		for label := range raw {
			labels = append(labels, label)
		}
		sort.Strings(labels)
		for _, label := range labels {
			label = strings.TrimSpace(label)
			if label == "" || seen[label] || !metricItemName.MatchString(label) {
				continue
			}
			seen[label] = true
			out = append(out, label)
		}
	}
	return out
}

var metricItemName = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)

func mergeCollectItems(node domain.WorkflowNode, items []string) []string {
	raw, ok := node.Params["collect_items"]
	if !ok || raw == nil {
		return items
	}
	extra := []string{}
	switch v := raw.(type) {
	case []string:
		extra = append(extra, v...)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				extra = append(extra, s)
			}
		}
	case string:
		for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '，' }) {
			extra = append(extra, part)
		}
	}
	if len(extra) == 0 {
		return items
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(items)+len(extra))
	for _, item := range append(append([]string{}, items...), extra...) {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

// serverSampleMetadata 把采集到的 Prometheus 指标与日志放进 RuleGo 载荷 metadata，
// 供时序异常推理、列表条件过滤、LLM 研判等服务器监控节点读取完整指标列表。
func serverSampleMetadata(deviceID string, sample map[string]any) map[string]any {
	meta := map[string]any{}
	if sample == nil {
		return meta
	}
	host := deviceID
	if raw, ok := sample["sample"]; ok {
		b, err := json.Marshal(raw)
		if err == nil {
			var sm map[string]any
			if json.Unmarshal(b, &sm) == nil {
				if h, ok := sm["host"].(string); ok && h != "" {
					host = h
				}
				if svc, ok := sm["service"].(string); ok && svc != "" {
					meta["service"] = svc
				}
			}
		}
	}
	meta["host"] = host
	if m, ok := sample["metrics"]; ok {
		b, err := json.Marshal(m)
		if err == nil {
			var mm map[string]any
			if json.Unmarshal(b, &mm) == nil {
				items := make([]map[string]any, 0, len(mm))
				keys := make([]string, 0, len(mm))
				for k := range mm {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					items = append(items, map[string]any{"metric": k, "key": k, "value": mm[k], "host": host})
				}
				meta["metrics"] = items
				if series := normalizeSeries(sample["metric_series"], host); len(series) > 0 {
					meta["metrics"] = series
				}
			} else {
				meta["metrics"] = m
			}
		} else if series := normalizeSeries(sample["metric_series"], host); len(series) > 0 {
			meta["metrics"] = series
		}
	}
	if logs, ok := sample["logs"]; ok {
		meta["logs"] = logs
	}
	if src, ok := sample["source"]; ok {
		meta["source"] = src
	}
	for _, k := range []string{"collect_error", "collected_at", "missing", "custom_promql", "custom_promql_results", "custom_promql_series", "log_source", "log_path", "log_scanned", "log_matched"} {
		if v, ok := sample[k]; ok {
			meta[k] = v
		}
	}
	return meta
}

// normalizeSeries 保留 Prometheus 序列（含自定义 PromQL 结果）的标签、查询语句与采样时间。
func normalizeSeries(v any, host string) []map[string]any {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var items []map[string]any
	if json.Unmarshal(b, &items) != nil {
		return nil
	}
	for _, it := range items {
		if h, ok := it["host"].(string); !ok || h == "" {
			it["host"] = host
		}
	}
	return items
}

func toStrParam(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
