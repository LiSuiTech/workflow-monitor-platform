package kimi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/nodes/servermon"
)

// ---------- 自定义 PromQL ----------

// PromSeries 一条 Prometheus 即时查询结果。
type PromSeries struct {
	Metric map[string]string
	Value  float64
	Time   time.Time
}

type promSeriesResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ResultType string          `json:"resultType"`
		Result     json.RawMessage `json:"result"`
	} `json:"data"`
}

func parsePromValue(v []any) (time.Time, float64, bool) {
	if len(v) < 2 {
		return time.Time{}, 0, false
	}
	raw, ok := v[1].(string)
	if !ok {
		return time.Time{}, 0, false
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return time.Time{}, 0, false
	}
	ts := time.Time{}
	if t, ok := v[0].(float64); ok {
		ts = time.UnixMilli(int64(t * 1000)).UTC()
	}
	return ts, n, true
}

// QuerySeries 执行任意 PromQL 即时查询，保留每条序列的标签。支持 vector 与 scalar。
func (c *ServerCollector) QuerySeries(ctx context.Context, expr string) ([]PromSeries, error) {
	cfg, err := c.prometheusConfig(ctx)
	if err != nil {
		return nil, err
	}
	endpoint := cfg.BaseURL + "/api/v1/query?query=" + url.QueryEscape(expr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("Prometheus 查询地址无效: %w", err)
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上 Prometheus: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 Prometheus 响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var parsed promSeriesResponse
		if json.Unmarshal(body, &parsed) == nil && parsed.Error != "" {
			return nil, fmt.Errorf("Prometheus 返回 HTTP %d: %s", resp.StatusCode, parsed.Error)
		}
		return nil, fmt.Errorf("Prometheus 返回 HTTP %d", resp.StatusCode)
	}
	var parsed promSeriesResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("Prometheus 响应不是查询结果")
	}
	if parsed.Status != "success" {
		msg := parsed.Error
		if msg == "" {
			msg = parsed.Status
		}
		return nil, fmt.Errorf("Prometheus 查询失败: %s", msg)
	}
	out := []PromSeries{}
	switch parsed.Data.ResultType {
	case "scalar", "string":
		var v []any
		if err := json.Unmarshal(parsed.Data.Result, &v); err == nil {
			if ts, n, ok := parsePromValue(v); ok {
				out = append(out, PromSeries{Metric: map[string]string{}, Value: n, Time: ts})
			}
		}
	default:
		var rows []struct {
			Metric map[string]string `json:"metric"`
			Value  []any             `json:"value"`
		}
		if err := json.Unmarshal(parsed.Data.Result, &rows); err != nil {
			return nil, fmt.Errorf("Prometheus 结果类型 %s 暂不支持即时取值", parsed.Data.ResultType)
		}
		for _, row := range rows {
			if ts, n, ok := parsePromValue(row.Value); ok {
				m := row.Metric
				if m == nil {
					m = map[string]string{}
				}
				out = append(out, PromSeries{Metric: m, Value: n, Time: ts})
			}
		}
	}
	return out, nil
}

// splitPromQL 支持在一个文本框里写多条 PromQL（按行或分号分隔），# 开头为注释。
func splitPromQL(raw string) []string {
	out := []string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for _, part := range strings.Split(line, ";") {
			part = strings.TrimSpace(part)
			if part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// ---------- 服务器采集请求 ----------

// ServerCollectRequest 描述一次服务器采集：Prometheus 指标项、自定义 PromQL 或日志采集条件。
type ServerCollectRequest struct {
	SourceKind  string // prometheus | log_collect
	Items       []string
	CustomPromQL string
	LogSource   string // file | docker | journald | http
	LogPath     string
	LogKeywords []string
	LogRegex    string
	LogLevels   []string
	LogMaxLines int
	LogLookbackSec int
}

func stringList(v any) []string {
	out := []string{}
	switch x := v.(type) {
	case []string:
		out = append(out, x...)
	case []any:
		for _, it := range x {
			out = append(out, toStrAny(it))
		}
	case string:
		for _, p := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == '，' || r == '\n' }) {
			out = append(out, p)
		}
	}
	res := out[:0]
	for _, s := range out {
		if s = strings.TrimSpace(s); s != "" {
			res = append(res, s)
		}
	}
	return res
}

func toStrAny(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func intAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	}
	return 0
}

// ServerCollectRequestFromParams 从输入节点参数构造采集请求。
func ServerCollectRequestFromParams(params map[string]any, items []string) ServerCollectRequest {
	req := ServerCollectRequest{Items: items, SourceKind: "prometheus"}
	if params == nil {
		return req
	}
	if k := strings.TrimSpace(toStrAny(params["source_kind"])); k != "" {
		req.SourceKind = k
	}
	req.CustomPromQL = strings.TrimSpace(toStrAny(params["custom_promql"]))
	req.LogSource = strings.TrimSpace(toStrAny(params["log_source"]))
	req.LogPath = strings.TrimSpace(toStrAny(params["log_path"]))
	req.LogKeywords = stringList(params["log_keywords"])
	req.LogRegex = strings.TrimSpace(toStrAny(params["log_regex"]))
	req.LogLevels = stringList(params["log_levels"])
	req.LogMaxLines = intAny(params["log_max_lines"])
	req.LogLookbackSec = intAny(params["log_lookback_sec"])
	return req
}

func deviceHost(device *domain.Device, sel promSelector) string {
	if sel.instance != "" {
		return sel.instance
	}
	if device != nil {
		return device.Name
	}
	return ""
}

// CollectWithRequest 按输入节点类型执行真实采集。
// 采集失败或结果为空时不返回错误，而是返回带 collect_error / 空列表的样本，
// 让下游「无数据告警」节点可以判定；启动前的配置错误仍由 PreflightRequest 拦截。
func (c *ServerCollector) CollectWithRequest(ctx context.Context, deviceID string, req ServerCollectRequest) (map[string]any, error) {
	if req.SourceKind == "log_collect" {
		return c.collectLogs(ctx, deviceID, req), nil
	}
	return c.collectPrometheus(ctx, deviceID, req), nil
}

// PreflightRequest 启动前检查采集配置。
func (c *ServerCollector) PreflightRequest(ctx context.Context, deviceID string, req ServerCollectRequest) error {
	if req.SourceKind == "log_collect" {
		if req.LogPath == "" && deviceID != "" && c.Devices != nil {
			if d, err := c.Devices.GetDevice(ctx, deviceID); err == nil {
				req.LogPath = strings.TrimSpace(d.LogSource)
			}
		}
		if req.LogPath == "" {
			return fmt.Errorf("日志采集输入未填写日志路径 / 服务名")
		}
		if req.LogRegex != "" {
			if _, err := regexp.Compile(req.LogRegex); err != nil {
				return fmt.Errorf("日志正则表达式无效: %v", err)
			}
		}
		src := req.LogSource
		if src == "" {
			src = "file"
		}
		if src == "file" || src == "docker" {
			p := c.resolveLogPath(src, req.LogPath)
			if _, err := os.Stat(p); err != nil {
				return fmt.Errorf("日志文件不可读: %s", p)
			}
		}
		return nil
	}
	if _, err := c.prometheusConfig(ctx); err != nil {
		return err
	}
	if deviceID == "" {
		return fmt.Errorf("Prometheus 指标采集需要绑定服务器设备")
	}
	_, _, err := c.serverSelector(ctx, deviceID)
	return err
}

func (c *ServerCollector) collectPrometheus(ctx context.Context, deviceID string, req ServerCollectRequest) map[string]any {
	now := time.Now().UTC()
	out := map[string]any{
		"logs":         []servermon.LogEntry{},
		"probes":       []servermon.Probe{},
		"source":       "prometheus",
		"collected_at": now,
	}
	fail := func(err error) map[string]any {
		out["metrics"] = map[string]float64{}
		out["metric_series"] = []map[string]any{}
		out["collect_error"] = err.Error()
		out["sample"] = servermon.Sample{Host: deviceID, CollectedAt: now, Metrics: map[string]float64{}}
		return out
	}
	cfg, err := c.prometheusConfig(ctx)
	if err != nil {
		return fail(err)
	}
	device, sel, err := c.serverSelector(ctx, deviceID)
	if err != nil {
		return fail(err)
	}
	host := deviceHost(device, sel)
	wanted := collectItems(req.Items)
	promqls := splitPromQL(req.CustomPromQL)
	if len(wanted) == 0 && len(promqls) == 0 {
		wanted = []string{"up"}
	}
	metrics := map[string]float64{}
	series := []map[string]any{}
	missing := []string{}
	errs := []string{}
	for _, item := range wanted {
		if !metricNameRe.MatchString(item) {
			errs = append(errs, "采集项不是 Prometheus 指标名: "+item)
			continue
		}
		expr := item + sel.matcher()
		rows, err := c.QuerySeries(ctx, expr)
		if err != nil {
			errs = append(errs, item+": "+err.Error())
			continue
		}
		if len(rows) == 0 {
			missing = append(missing, item)
			continue
		}
		best := rows[0]
		for _, r := range rows[1:] {
			if r.Value > best.Value {
				best = r
			}
		}
		metrics[item] = best.Value
		for _, r := range rows {
			h := host
			if inst := r.Metric["instance"]; inst != "" {
				h = inst
			}
			series = append(series, map[string]any{
				"metric": item, "key": item, "value": r.Value, "host": h,
				"labels": r.Metric, "query": expr, "sample_time": r.Time, "source": "prometheus",
			})
		}
	}
	customCount := 0
	customResults := []map[string]any{}
	for i, expr := range promqls {
		rows, err := c.QuerySeries(ctx, expr)
		entry := map[string]any{"query": expr, "series": len(rows)}
		if err != nil {
			entry["error"] = err.Error()
			errs = append(errs, "自定义 PromQL "+expr+": "+err.Error())
			customResults = append(customResults, entry)
			continue
		}
		if len(rows) == 0 {
			missing = append(missing, "promql:"+expr)
		}
		for _, r := range rows {
			name := r.Metric["__name__"]
			if name == "" {
				name = fmt.Sprintf("custom_promql_%d", i+1)
			}
			h := host
			if inst := r.Metric["instance"]; inst != "" {
				h = inst
			}
			series = append(series, map[string]any{
				"metric": name, "key": name, "value": r.Value, "host": h,
				"labels": r.Metric, "query": expr, "sample_time": r.Time, "source": "custom_promql",
			})
			customCount++
		}
		customResults = append(customResults, entry)
	}
	sampleMetrics := map[string]float64{}
	for k, v := range metrics {
		sampleMetrics[k] = v
	}
	out["metrics"] = metrics
	out["metric_series"] = series
	out["missing"] = missing
	out["custom_promql"] = req.CustomPromQL
	out["custom_promql_results"] = customResults
	out["custom_promql_series"] = customCount
	out["prometheus_url"] = cfg.BaseURL
	out["sample"] = servermon.Sample{Host: host, Service: sel.job, CollectedAt: now, Metrics: sampleMetrics}
	if len(errs) > 0 {
		out["collect_error"] = strings.Join(errs, "; ")
	}
	return out
}

// ---------- 日志采集 ----------

func (c *ServerCollector) logRoot() string {
	if v := strings.TrimSpace(os.Getenv("LOG_COLLECT_ROOT")); v != "" {
		return v
	}
	return "/var/log/wmp"
}

func (c *ServerCollector) resolveLogPath(source, p string) string {
	p = strings.TrimSpace(p)
	if source == "docker" && !strings.Contains(p, "/") {
		return filepath.Join(c.logRoot(), "docker", p+".log")
	}
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.logRoot(), p)
}

type rawLogLine struct {
	text string
	ts   time.Time
}

func tailFile(path string, maxBytes int64) ([]rawLogLine, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() > maxBytes {
		if _, err := f.Seek(st.Size()-maxBytes, io.SeekStart); err != nil {
			return nil, err
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	if st.Size() > maxBytes && len(lines) > 0 {
		lines = lines[1:]
	}
	out := make([]rawLogLine, 0, len(lines))
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		out = append(out, rawLogLine{text: l})
	}
	return out, nil
}

func (c *ServerCollector) readLogSource(ctx context.Context, source, path string, lookbackSec int) ([]rawLogLine, string, error) {
	switch source {
	case "http":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, path, err
		}
		resp, err := c.client().Do(req)
		if err != nil {
			return nil, path, fmt.Errorf("读取日志接口失败: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return nil, path, fmt.Errorf("日志接口返回 HTTP %d", resp.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return nil, path, err
		}
		out := []rawLogLine{}
		for _, l := range strings.Split(string(body), "\n") {
			if strings.TrimSpace(l) != "" {
				out = append(out, rawLogLine{text: l})
			}
		}
		return out, path, nil
	case "journald":
		bin, err := exec.LookPath("journalctl")
		if err != nil {
			// 没有 journalctl 时，允许读取 journal 导出的文本文件。
			p := c.resolveLogPath("file", path)
			if st, serr := os.Stat(p); serr == nil && !st.IsDir() {
				lines, rerr := tailFile(p, 4<<20)
				return lines, p, rerr
			}
			return nil, path, fmt.Errorf("当前运行环境没有 journalctl，且 %s 不是可读的 journal 导出文件", p)
		}
		if lookbackSec <= 0 {
			lookbackSec = 300
		}
		args := []string{"--no-pager", "-o", "short-iso", "--since", fmt.Sprintf("-%ds", lookbackSec)}
		if path != "" {
			args = append(args, "-u", path)
		}
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		out, err := exec.CommandContext(cctx, bin, args...).Output()
		if err != nil {
			return nil, "journalctl " + path, fmt.Errorf("journalctl 执行失败: %w", err)
		}
		lines := []rawLogLine{}
		sc := bufio.NewScanner(strings.NewReader(string(out)))
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) != "" {
				lines = append(lines, rawLogLine{text: sc.Text()})
			}
		}
		return lines, "journalctl " + path, nil
	default:
		p := c.resolveLogPath(source, path)
		lines, err := tailFile(p, 4<<20)
		if err != nil {
			return nil, p, fmt.Errorf("读取日志文件失败: %w", err)
		}
		return lines, p, nil
	}
}

var (
	levelWordRe = regexp.MustCompile(`(?i)(?:^|[\s\[\(\|"'=:,])(TRACE|DEBUG|INFO|NOTICE|WARN|WARNING|ERROR|ERR|FATAL|CRITICAL|CRIT|PANIC)(?:$|[\s\]\)\|"':,])`)
	tsRes       = []*regexp.Regexp{
		regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?`),
	}
)

func normalizeLevel(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "warning", "warn":
		return "warn"
	case "err", "error":
		return "error"
	case "critical", "crit", "fatal", "panic":
		return "fatal"
	case "notice", "info":
		return "info"
	case "debug", "trace":
		return "debug"
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func parseLogTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999Z0700", "2006-01-02 15:04:05.999999", "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

// parseLogLine 解析一行日志：支持 Docker json-file 格式、JSON 日志和普通文本。
func parseLogLine(line string) (ts time.Time, level, message string) {
	message = strings.TrimRight(line, "\n")
	trimmed := strings.TrimSpace(message)
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if json.Unmarshal([]byte(trimmed), &obj) == nil {
			if inner, ok := obj["log"].(string); ok { // docker json-file
				if t, ok := obj["time"].(string); ok {
					ts = parseLogTime(t)
				}
				_, level, message = parseLogLine(inner)
				return ts, level, message
			}
			for _, k := range []string{"level", "lvl", "severity", "LEVEL"} {
				if v, ok := obj[k]; ok {
					level = normalizeLevel(toStrAny(v))
					break
				}
			}
			for _, k := range []string{"msg", "message"} {
				if v, ok := obj[k].(string); ok {
					message = v
					break
				}
			}
			for _, k := range []string{"time", "ts", "timestamp", "@timestamp"} {
				if v, ok := obj[k].(string); ok {
					ts = parseLogTime(v)
					break
				}
			}
		}
	}
	if ts.IsZero() {
		if m := tsRes[0].FindString(message); m != "" {
			ts = parseLogTime(m)
		}
	}
	if level == "" {
		if m := levelWordRe.FindStringSubmatch(message); len(m) > 1 {
			level = normalizeLevel(m[1])
		}
	}
	if level == "" {
		level = "info"
	}
	return ts, level, strings.TrimSpace(message)
}

func (c *ServerCollector) collectLogs(ctx context.Context, deviceID string, req ServerCollectRequest) map[string]any {
	now := time.Now().UTC()
	host := deviceID
	var device *domain.Device
	if deviceID != "" && c.Devices != nil {
		if d, err := c.Devices.GetDevice(ctx, deviceID); err == nil {
			device = d
			host = d.Name
			if inst := metaString(d.Meta, "prometheus_instance"); inst != "" {
				host = inst
			}
			if req.LogPath == "" {
				req.LogPath = strings.TrimSpace(d.LogSource)
			}
		}
	}
	source := req.LogSource
	if source == "" {
		source = "file"
	}
	out := map[string]any{
		"source":       "log_collect",
		"log_source":   source,
		"collected_at": now,
		"metrics":      map[string]float64{},
		"probes":       []servermon.Probe{},
	}
	logs := []map[string]any{}
	finish := func(readErr error, scanned int, resolved string) map[string]any {
		out["logs"] = logs
		out["log_path"] = resolved
		out["log_scanned"] = scanned
		out["log_matched"] = len(logs)
		out["sample"] = servermon.Sample{Host: host, CollectedAt: now, Metrics: map[string]float64{}}
		if readErr != nil {
			out["collect_error"] = readErr.Error()
		}
		return out
	}
	if req.LogPath == "" {
		return finish(fmt.Errorf("日志采集输入未填写日志路径 / 服务名"), 0, "")
	}
	var re *regexp.Regexp
	if req.LogRegex != "" {
		var err error
		re, err = regexp.Compile(req.LogRegex)
		if err != nil {
			return finish(fmt.Errorf("日志正则表达式无效: %v", err), 0, req.LogPath)
		}
	}
	lines, resolved, err := c.readLogSource(ctx, source, req.LogPath, req.LogLookbackSec)
	if err != nil {
		return finish(err, 0, resolved)
	}
	levels := map[string]bool{}
	for _, lv := range req.LogLevels {
		levels[normalizeLevel(lv)] = true
	}
	lookback := req.LogLookbackSec
	if lookback <= 0 {
		lookback = 300
	}
	cutoff := now.Add(-time.Duration(lookback) * time.Second)
	maxLines := req.LogMaxLines
	if maxLines <= 0 {
		maxLines = 500
	}
	scanned := 0
	for _, raw := range lines {
		ts, level, message := parseLogLine(raw.text)
		scanned++
		if !ts.IsZero() && ts.Before(cutoff) {
			continue
		}
		if len(levels) > 0 && !levels[level] {
			continue
		}
		if len(req.LogKeywords) > 0 {
			hit := false
			lower := strings.ToLower(message)
			for _, kw := range req.LogKeywords {
				if strings.Contains(lower, strings.ToLower(kw)) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
		}
		if re != nil && !re.MatchString(message) {
			continue
		}
		entry := map[string]any{
			"level": level, "message": message, "host": host, "source": source, "path": resolved,
		}
		if !ts.IsZero() {
			entry["timestamp"] = ts.UTC().Format(time.RFC3339Nano)
			entry["timestamp_ms"] = ts.UnixMilli()
		}
		logs = append(logs, entry)
	}
	if len(logs) > maxLines {
		logs = logs[len(logs)-maxLines:]
	}
	_ = device
	return finish(nil, scanned, resolved)
}

