// Package dashboard 数据看板：后台每 2 秒采样真实系统与业务指标，内存环形缓冲保留最近 30 个点（近 60 秒）。
package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"workflow-monitor-platform/pkg/evidence"
	"workflow-monitor-platform/pkg/storage"
)

const (
	sampleInterval = 2 * time.Second
	ringSize       = 30
	liveStaleAfter = 20 * time.Second
)

// Point 曲线上的一个采样点。
type Point struct {
	T int64   `json:"t"` // Unix 毫秒
	V float64 `json:"v"`
}

type Sampler struct {
	store      storage.Store
	runtimeURL string
	client     *http.Client

	mu       sync.RWMutex
	cpu      []Point
	mem      []Point
	load     []Point
	fps      []Point
	dets     []Point
	prevCPU  *CPUTimes
	last     snapshot
	started  time.Time
	samples  int
	sysErr   string
	evidence evidenceUsage
}

type evidenceUsage struct {
	Objects   int64
	Bytes     int64
	OK        bool
	Err       string
	Bucket    string
	UpdatedAt time.Time
}

type snapshot struct {
	At          time.Time
	CPUPercent  float64
	CPUOK       bool
	MemPercent  float64
	MemUsed     uint64
	MemTotal    uint64
	MemOK       bool
	Load1       float64
	LoadOK      bool
	FPS         float64
	Detections  int
	RuntimeOK   bool
	RuntimeErr  string
	RunningLive int
	Devices     DeviceOverview
	Tasks       TaskOverview
	BusinessErr string
}

type DeviceOverview struct {
	Total    int          `json:"total"`
	Online   int          `json:"online"`
	Offline  int          `json:"offline"`
	Abnormal int          `json:"abnormal"`
	Rule     string       `json:"rule"`
	Items    []DeviceItem `json:"items"`
}

type DeviceItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

type TaskOverview struct {
	Total    int            `json:"total"`
	Running  int            `json:"running"`
	Idle     int            `json:"idle"`
	Abnormal int            `json:"abnormal"`
	ByStatus map[string]int `json:"by_status"`
	Source   string         `json:"source"`
}

func NewSampler(store storage.Store, runtimeURL string) *Sampler {
	if runtimeURL == "" {
		runtimeURL = "http://workflow-runtime:8082"
	}
	return &Sampler{
		store:      store,
		runtimeURL: strings.TrimRight(runtimeURL, "/"),
		client:     &http.Client{Timeout: 3 * time.Second},
		started:    time.Now(),
	}
}

// Start 启动后台采样循环。
func (s *Sampler) Start(ctx context.Context) {
	go func() {
		s.refreshEvidence(ctx)
		s.sample(ctx)
		t := time.NewTicker(sampleInterval)
		defer t.Stop()
		ev := time.NewTicker(60 * time.Second)
		defer ev.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.sample(ctx)
			case <-ev.C:
				s.refreshEvidence(ctx)
			}
		}
	}()
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func push(buf []Point, p Point) []Point {
	buf = append(buf, p)
	if len(buf) > ringSize {
		buf = buf[len(buf)-ringSize:]
	}
	return buf
}

func (s *Sampler) sample(ctx context.Context) {
	now := time.Now()
	snap := snapshot{At: now}
	var errs []string

	if cur, err := readCPUTimes(); err == nil {
		s.mu.Lock()
		prev := s.prevCPU
		c := cur
		s.prevCPU = &c
		s.mu.Unlock()
		if prev != nil && cur.Total > prev.Total {
			dTotal := float64(cur.Total - prev.Total)
			dIdle := float64(cur.Idle - prev.Idle)
			snap.CPUPercent = round2((1 - dIdle/dTotal) * 100)
			snap.CPUOK = true
		}
	} else {
		errs = append(errs, err.Error())
	}
	if pct, used, total, err := readMemPercent(); err == nil {
		snap.MemPercent, snap.MemUsed, snap.MemTotal, snap.MemOK = round2(pct), used, total, true
	} else {
		errs = append(errs, err.Error())
	}
	if l, err := readLoad1(); err == nil {
		snap.Load1, snap.LoadOK = l, true
	} else {
		errs = append(errs, err.Error())
	}

	s.collectBusiness(ctx, &snap)

	ms := now.UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.samples++
	if snap.CPUOK {
		s.cpu = push(s.cpu, Point{ms, snap.CPUPercent})
	}
	if snap.MemOK {
		s.mem = push(s.mem, Point{ms, snap.MemPercent})
	}
	if snap.LoadOK {
		s.load = push(s.load, Point{ms, snap.Load1})
	}
	if snap.RuntimeOK {
		s.fps = push(s.fps, Point{ms, round2(snap.FPS)})
		s.dets = push(s.dets, Point{ms, float64(snap.Detections)})
	}
	s.last = snap
	s.sysErr = strings.Join(errs, "; ")
}

type rtInstance struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	DeviceIDs []string `json:"device_ids"`
}

type rtLive struct {
	Status         string     `json:"status"`
	FPS            float64    `json:"fps"`
	DetectionCount int        `json:"detection_count"`
	HasFrame       bool       `json:"has_frame"`
	UpdatedAt      *time.Time `json:"updated_at"`
}

func (s *Sampler) getJSON(ctx context.Context, path string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.runtimeURL+path, nil)
	if err != nil {
		return err
	}
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("runtime %s: status %d", path, res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(dst)
}

func (s *Sampler) collectBusiness(ctx context.Context, snap *snapshot) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var instances []rtInstance
	runtimeOK := true
	if err := s.getJSON(cctx, "/api/v1/instances", &instances); err != nil {
		runtimeOK = false
		snap.RuntimeErr = err.Error()
		// 运行时不可达时退回数据库中的实例记录
		if dbInst, derr := s.store.ListInstances(cctx); derr == nil {
			for _, in := range dbInst {
				instances = append(instances, rtInstance{ID: in.ID, Name: in.Name, Status: string(in.Status), DeviceIDs: in.DeviceIDs})
			}
		} else {
			snap.BusinessErr = derr.Error()
		}
	}

	tasks := TaskOverview{ByStatus: map[string]int{}, Source: "workflow-runtime /api/v1/instances"}
	if !runtimeOK {
		tasks.Source = "PostgreSQL workflow_instances（workflow-runtime 不可达）"
	}
	type devLive struct {
		online bool
		stale  bool
	}
	devState := map[string]*devLive{}
	failedDevs := map[string]bool{}
	seenDev := map[string]bool{}
	for _, in := range instances {
		tasks.Total++
		tasks.ByStatus[in.Status]++
		switch in.Status {
		case "running", "starting":
			tasks.Running++
		case "failed", "error":
			tasks.Abnormal++
		default:
			tasks.Idle++
		}
		// 实例列表按时间倒序，首次出现即该设备最近一次任务
		for _, d := range in.DeviceIDs {
			if !seenDev[d] {
				seenDev[d] = true
				if in.Status == "failed" || in.Status == "error" {
					failedDevs[d] = true
				}
			}
		}
		if in.Status != "running" || !runtimeOK {
			continue
		}
		var live rtLive
		if err := s.getJSON(cctx, "/api/v1/instances/"+in.ID+"/live", &live); err != nil {
			continue
		}
		snap.FPS += live.FPS
		snap.Detections += live.DetectionCount
		snap.RunningLive++
		fresh := live.HasFrame && live.UpdatedAt != nil && time.Since(*live.UpdatedAt) <= liveStaleAfter
		for _, d := range in.DeviceIDs {
			st := devState[d]
			if st == nil {
				st = &devLive{}
				devState[d] = st
			}
			if fresh {
				st.online = true
			} else {
				st.stale = true
			}
		}
	}
	snap.RuntimeOK = runtimeOK
	snap.Tasks = tasks

	devs, err := s.store.ListDevices(cctx)
	if err != nil {
		snap.BusinessErr = err.Error()
		return
	}
	ov := DeviceOverview{
		Rule:  "在线=设备已启用且绑定的运行中实例在最近 20 秒内持续输出画面；异常=设备已停用，或运行中实例超过 20 秒无新画面，或设备最近一次任务状态为 failed 且当前不在线；其余为离线",
		Items: []DeviceItem{},
	}
	for _, d := range devs {
		ov.Total++
		item := DeviceItem{ID: d.ID, Name: d.Name, Type: string(d.Type)}
		st := devState[d.ID]
		switch {
		case !d.Enabled:
			item.State, item.Reason = "abnormal", "设备已停用"
		case st != nil && st.online:
			item.State, item.Reason = "online", "运行中实例正在输出实时画面"
		case st != nil && st.stale:
			item.State, item.Reason = "abnormal", "运行中实例超过 20 秒没有新画面"
		case failedDevs[d.ID]:
			item.State, item.Reason = "abnormal", "该设备存在失败的任务实例"
		default:
			item.State, item.Reason = "offline", "当前没有运行中的实例"
		}
		switch item.State {
		case "online":
			ov.Online++
		case "abnormal":
			ov.Abnormal++
		default:
			ov.Offline++
		}
		ov.Items = append(ov.Items, item)
	}
	snap.Devices = ov
}

type bucketUsage interface {
	BucketUsage(ctx context.Context) (int64, int64, error)
	Bucket() string
}

func (s *Sampler) refreshEvidence(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	u := evidenceUsage{UpdatedAt: time.Now()}
	store := evidence.NewStoreFromEnv()
	if b, ok := store.(bucketUsage); ok {
		u.Bucket = b.Bucket()
		objs, bytes, err := b.BucketUsage(cctx)
		if err != nil {
			u.Err = "MinIO 桶容量读取失败"
		} else {
			u.Objects, u.Bytes, u.OK = objs, bytes, true
		}
	} else {
		u.Err = "MinIO 未配置"
	}
	s.mu.Lock()
	s.evidence = u
	s.mu.Unlock()
}

func delta(buf []Point) *float64 {
	if len(buf) < 2 {
		return nil
	}
	d := round2(buf[len(buf)-1].V - buf[0].V)
	return &d
}

func copyPoints(buf []Point) []Point {
	out := make([]Point, len(buf))
	copy(out, buf)
	return out
}

// Overview 生成 /api/v1/dashboard/overview 的响应。
func (s *Sampler) Overview(ctx context.Context) (map[string]any, error) {
	s.mu.RLock()
	last := s.last
	cpu, mem, load := copyPoints(s.cpu), copyPoints(s.mem), copyPoints(s.load)
	fps, dets := copyPoints(s.fps), copyPoints(s.dets)
	samples := s.samples
	sysErr := s.sysErr
	ev := s.evidence
	started := s.started
	s.mu.RUnlock()

	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	recent := []storage.AlarmRecord{}
	var labelDist []storage.DashboardLabelCount
	alarms24h := 0
	alarmTotal := 0
	alarmErr := ""
	if rs, ok := s.store.(storage.AlarmRecordStore); ok {
		items, total, err := rs.QueryAlarmRecords(cctx, storage.AlarmRecordQuery{Page: 1, PageSize: 12})
		if err != nil {
			alarmErr = err.Error()
		} else {
			recent = items
			alarmTotal = total
		}
	}
	if pg, ok := s.store.(*storage.PostgresStore); ok {
		dist, total, all, err := pg.AlarmLabelDistribution(cctx, time.Now().Add(-24*time.Hour))
		if err != nil {
			alarmErr = err.Error()
		} else {
			labelDist, alarms24h, alarmTotal = dist, total, all
		}
	}
	if labelDist == nil {
		labelDist = []storage.DashboardLabelCount{}
	}
	sort.SliceStable(labelDist, func(i, j int) bool { return labelDist[i].Count > labelDist[j].Count })

	diskTotal, diskUsed, diskFree, derr := readDisk("/")
	disk := map[string]any{
		"path":              "/",
		"source":            "statfs(/)：workflow-admin 容器根文件系统（Docker 虚拟机磁盘）",
		"evidence_source":   "MinIO 桶 " + ev.Bucket + " 对象大小合计（ListObjectsV2）",
		"evidence_bytes":    ev.Bytes,
		"evidence_objects":  ev.Objects,
		"evidence_ok":       ev.OK,
		"evidence_location": "告警证据保存在宿主机外接扩展盘的 MinIO 数据目录，不占用容器根文件系统，因此单独列出、不从已用空间中扣减",
	}
	if derr == nil {
		disk["total_bytes"] = diskTotal
		disk["used_bytes"] = diskUsed
		disk["free_bytes"] = diskFree
		if diskTotal > 0 {
			disk["used_percent"] = round2(float64(diskUsed) / float64(diskTotal) * 100)
		}
	} else {
		disk["error"] = derr.Error()
	}
	if ev.Err != "" {
		disk["evidence_error"] = ev.Err
	}

	devices := last.Devices
	if devices.Items == nil {
		devices.Items = []DeviceItem{}
	}
	tasks := last.Tasks
	if tasks.ByStatus == nil {
		tasks.ByStatus = map[string]int{}
	}

	return map[string]any{
		"generated_at":        time.Now(),
		"sampled_at":          last.At,
		"sampler_started_at":  started,
		"sample_interval_sec": int(sampleInterval.Seconds()),
		"window_sec":          60,
		"samples":             samples,
		"devices":             devices,
		"tasks":               tasks,
		"system": map[string]any{
			"cpu_percent":    last.CPUPercent,
			"memory_percent": last.MemPercent,
			"memory_used":    last.MemUsed,
			"memory_total":   last.MemTotal,
			"load1":          last.Load1,
			"cpu_ok":         last.CPUOK,
			"memory_ok":      last.MemOK,
			"load_ok":        last.LoadOK,
			"source":         systemSource,
			"error":          sysErr,
		},
		"inference": map[string]any{
			"fps":               round2(last.FPS),
			"detections":        last.Detections,
			"running_instances": last.Tasks.Running,
			"live_instances":    last.RunningLive,
			"runtime_ok":        last.RuntimeOK,
			"runtime_error":     last.RuntimeErr,
			"source":            "workflow-runtime 各运行中实例 /live 的 fps 之和与 detection_count 之和",
		},
		"series": map[string]any{
			"cpu":        cpu,
			"memory":     mem,
			"load1":      load,
			"fps":        fps,
			"detections": dets,
		},
		"delta_60s": map[string]any{
			"cpu":        delta(cpu),
			"memory":     delta(mem),
			"load1":      delta(load),
			"fps":        delta(fps),
			"detections": delta(dets),
		},
		"disk":           disk,
		"alarms_24h":     map[string]any{"total": alarms24h, "by_label": labelDist, "source": "PostgreSQL alarm_records 最近 24 小时按 label 聚合"},
		"alarm_total":    alarmTotal,
		"recent_alarms":  recent,
		"alarm_error":    alarmErr,
		"business_error": last.BusinessErr,
	}, nil
}
