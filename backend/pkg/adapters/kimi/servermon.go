package kimi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/nodes/servermon"
	"workflow-monitor-platform/pkg/ports"
)

type DeviceLookup interface {
	GetDevice(context.Context, string) (*domain.Device, error)
}

// PlatformSettingLookup 读取平台级配置，例如 Prometheus 连接。
type PlatformSettingLookup interface {
	GetPlatformSetting(context.Context, string) (string, error)
}

// ServerCollector 通过平台 Prometheus 地址采集服务器指标。
// 不再请求设备上的旧日志地址 / 指标地址，也不解析旧 Sample JSON。
type ServerCollector struct {
	Devices    DeviceLookup
	Settings   PlatformSettingLookup
	HTTPClient *http.Client
	// Collector 保留字段以兼容旧构造，采集路径不再使用。
	Collector servermon.Collector
}

const prometheusSettingKey = "prometheus"

var metricNameRe = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)

func (c *ServerCollector) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 8 * time.Second}
}

func (c *ServerCollector) prometheusConfig(ctx context.Context) (*domain.PrometheusConfig, error) {
	if c.Settings == nil {
		return nil, fmt.Errorf("未配置 Prometheus")
	}
	raw, err := c.Settings.GetPlatformSetting(ctx, prometheusSettingKey)
	if err != nil {
		return nil, fmt.Errorf("读取 Prometheus 配置失败: %w", err)
	}
	cfg := &domain.PrometheusConfig{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), cfg); err != nil {
			return nil, fmt.Errorf("Prometheus 配置无法解析")
		}
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		return nil, fmt.Errorf("未配置 Prometheus")
	}
	if !cfg.Enabled {
		return nil, fmt.Errorf("Prometheus 未启用")
	}
	return cfg, nil
}

func metaString(meta map[string]any, key string) string {
	if meta == nil {
		return ""
	}
	v, ok := meta[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func escapeLabelValue(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\\\`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return v
}

type promSelector struct {
	instance string
	job      string
	extra    [][2]string
}

func (s promSelector) matcher() string {
	parts := make([]string, 0, 2+len(s.extra))
	if s.instance != "" {
		parts = append(parts, `instance="`+escapeLabelValue(s.instance)+`"`)
	}
	if s.job != "" {
		parts = append(parts, `job="`+escapeLabelValue(s.job)+`"`)
	}
	for _, kv := range s.extra {
		parts = append(parts, kv[0]+`="`+escapeLabelValue(kv[1])+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func parseExtraLabels(raw string) ([][2]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	fields := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '，' || r == ';' })
	out := make([][2]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		k, v, ok := strings.Cut(f, "=")
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"`)
		if !ok || k == "" {
			return nil, fmt.Errorf("附加标签格式无效: %s", f)
		}
		if !metricNameRe.MatchString(k) {
			return nil, fmt.Errorf("附加标签名无效: %s", k)
		}
		out = append(out, [2]string{k, v})
	}
	return out, nil
}

func (c *ServerCollector) serverSelector(ctx context.Context, deviceID string) (*domain.Device, promSelector, error) {
	if c.Devices == nil {
		return nil, promSelector{}, fmt.Errorf("server %s has no device lookup", deviceID)
	}
	device, err := c.Devices.GetDevice(ctx, deviceID)
	if err != nil {
		return nil, promSelector{}, err
	}
	if device.Type != domain.DeviceServer {
		return nil, promSelector{}, fmt.Errorf("device %s is not a server", deviceID)
	}
	sel := promSelector{
		instance: metaString(device.Meta, "prometheus_instance"),
		job:      metaString(device.Meta, "prometheus_job"),
	}
	extra, err := parseExtraLabels(metaString(device.Meta, "prometheus_labels"))
	if err != nil {
		return nil, promSelector{}, err
	}
	sel.extra = extra
	if sel.instance == "" && sel.job == "" && len(sel.extra) == 0 {
		return nil, promSelector{}, fmt.Errorf("服务器 %s 未登记 Prometheus 标识", device.Name)
	}
	return device, sel, nil
}

type promQueryResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Value  []any             `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

func (c *ServerCollector) query(ctx context.Context, base, expr string) ([]float64, error) {
	endpoint := base + "/api/v1/query?query=" + url.QueryEscape(expr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("Prometheus 查询地址无效: %w", err)
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上 Prometheus: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 Prometheus 响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Prometheus 返回 HTTP %d", resp.StatusCode)
	}
	var parsed promQueryResponse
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
	values := make([]float64, 0, len(parsed.Data.Result))
	for _, item := range parsed.Data.Result {
		if len(item.Value) < 2 {
			continue
		}
		raw, ok := item.Value[1].(string)
		if !ok {
			continue
		}
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			continue
		}
		values = append(values, n)
	}
	return values, nil
}

func collectItems(items []string) []string {
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

// Preflight 在启动服务器采集前确认平台 Prometheus 和设备标识可用。
func (c *ServerCollector) Preflight(ctx context.Context, deviceID string) error {
	if _, err := c.prometheusConfig(ctx); err != nil {
		return err
	}
	_, _, err := c.serverSelector(ctx, deviceID)
	return err
}

func (c *ServerCollector) Collect(ctx context.Context, deviceID string, items []string) (map[string]any, error) {
	cfg, err := c.prometheusConfig(ctx)
	if err != nil {
		return nil, err
	}
	device, sel, err := c.serverSelector(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	wanted := collectItems(items)
	if len(wanted) == 0 {
		// 未勾选采集项时只查存活 up，用来确认这条 Prometheus 查询能执行，不编造其它指标。
		wanted = []string{"up"}
	}
	metrics := map[string]float64{}
	missing := make([]string, 0)
	for _, item := range wanted {
		if !metricNameRe.MatchString(item) {
			return nil, fmt.Errorf("采集项不是 Prometheus 指标名: %s", item)
		}
		expr := item + sel.matcher()
		values, err := c.query(ctx, cfg.BaseURL, expr)
		if err != nil {
			return nil, err
		}
		if len(values) == 0 {
			missing = append(missing, item)
			continue
		}
		best := values[0]
		for _, v := range values[1:] {
			if v > best {
				best = v
			}
		}
		metrics[item] = best
	}
	if len(metrics) == 0 {
		return nil, fmt.Errorf("Prometheus 没有返回服务器 %s 的采集项: %s", device.Name, strings.Join(missing, ","))
	}
	host := sel.instance
	if host == "" {
		host = device.Name
	}
	sample := servermon.Sample{
		Host:        host,
		Service:     sel.job,
		CollectedAt: time.Now().UTC(),
		Metrics:     metrics,
	}
	return map[string]any{
		"sample":  sample,
		"metrics": metrics,
		"logs":    []servermon.LogEntry{},
		"probes":  []servermon.Probe{},
		"source":  "prometheus",
		"missing": missing,
	}, nil
}
func (c *ServerCollector) Evaluate(_ context.Context, deviceID string, metrics map[string]any, thresholds map[string]domain.MetricRule) ([]domain.Detection, error) {
	sample, ok := metrics["sample"].(servermon.Sample)
	if !ok {
		return nil, fmt.Errorf("server sample is missing or has an invalid type")
	}
	evaluator := servermon.Evaluator{}
	for metric, rule := range thresholds {
		value := rule.Threshold
		if domain.MetricDirectionBelow(rule.Direction) {
			evaluator.Rules = append(evaluator.Rules, servermon.Rule{Metric: metric, Min: &value})
			continue
		}
		evaluator.Rules = append(evaluator.Rules, servermon.Rule{Metric: metric, Max: &value})
	}
	anomalies := evaluator.Evaluate(sample)
	out := make([]domain.Detection, 0, len(anomalies))
	for _, anomaly := range anomalies {
		label := anomaly.Metric
		if label == "" {
			label = anomaly.Kind
		}
		confidence := 0.8
		if strings.EqualFold(anomaly.Severity, "critical") {
			confidence = 1
		}
		host := anomaly.Host
		if host == "" {
			host = deviceID
		}
		evidence := map[string]any{
			"host": host, "service": anomaly.Service, "kind": anomaly.Kind,
			"metric": anomaly.Metric, "value": anomaly.Value, "severity": anomaly.Severity,
			"message": anomaly.Message, "observed_at": anomaly.ObservedAt,
		}
		for key, value := range anomaly.Evidence {
			evidence[key] = value
		}
		out = append(out, domain.Detection{Label: label, Confidence: confidence, TrackID: anomaly.ID, Algorithm: "servermon", Evidence: evidence})
	}
	return out, nil
}

var _ ports.ServerCollector = (*ServerCollector)(nil)
