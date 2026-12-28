package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rulego/rulego"
	"github.com/rulego/rulego/api/types"

	"workflow-monitor-platform/pkg/domain"
)

// 服务器监控场景补充节点：趋势预测、日志异常识别（推理）；指标阈值判断、无数据告警、
// 静默或维护窗口、告警级别映射（后处理）；告警恢复通知、工单输出（输出）。

func init() {
	_ = rulego.Registry.Register(&TrendForecastNode{})
	_ = rulego.Registry.Register(&LogAnomalyNode{})
	_ = rulego.Registry.Register(&MetricThresholdNode{})
	_ = rulego.Registry.Register(&NoDataAlertNode{})
	_ = rulego.Registry.Register(&SilenceWindowNode{})
	_ = rulego.Registry.Register(&SeverityMapNode{})
	_ = rulego.Registry.Register(&AlertRecoveryNode{})
	_ = rulego.Registry.Register(&TicketOutputNode{})
}

// ---------- 通用辅助 ----------

func cfgStrings(c map[string]any, key string) []string {
	v, ok := c[key]
	if !ok || v == nil {
		return nil
	}
	out := []string{}
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			if s := strings.TrimSpace(toStr(it)); s != "" {
				out = append(out, s)
			}
		}
	case []string:
		for _, s := range x {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, p := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == '，' || r == '\n' }) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func cfgList(c map[string]any, key string) []map[string]any {
	v, ok := c[key]
	if !ok || v == nil {
		return nil
	}
	return normalizeList(v)
}

func payloadHost(p *FramePayload) string {
	if p.Metadata != nil {
		if h := toStr(p.Metadata["host"]); h != "" {
			return h
		}
	}
	return p.DeviceID
}

func payloadLogs(p *FramePayload) []map[string]any {
	if p.Metadata == nil {
		return nil
	}
	return normalizeList(p.Metadata["logs"])
}

// payloadAbnormal 综合判断当前载荷是否处于异常状态。
func payloadAbnormal(p *FramePayload) bool {
	if p.Metadata != nil {
		if b, ok := toBool(p.Metadata["silenced"]); ok && b {
			return false
		}
		for _, k := range []string{"param_judge_passed", "list_filter_passed", "duration_window_passed", "metric_threshold_passed"} {
			if v, ok := p.Metadata[k]; ok {
				if b, ok := toBool(v); ok && !b {
					return false
				}
			}
		}
		if b, ok := toBool(p.Metadata["no_data"]); ok && b {
			return true
		}
		if b, ok := toBool(p.Metadata["metric_threshold_passed"]); ok && b {
			return true
		}
	}
	return len(p.Detections) > 0 || payloadAnomaly(p)
}

func setModelFlag(p *FramePayload, key string, v any) {
	mo := modelOutput(p)
	mo[key] = v
	ensureMeta(p)[key] = v
}

// markAbnormal 把节点判定的异常写入 model_output，并在没有检测结果时补一条服务器异常检测，
// 使后续告警记录与运维输出能够拿到这条异常。
func markAbnormal(p *FramePayload, label, severity, summary string, evidence map[string]any) {
	mo := modelOutput(p)
	mo["is_anomaly"] = true
	mo["need_alert"] = true
	if severity != "" {
		if cur := toStr(mo["severity"]); severityRank(severity) >= severityRank(cur) {
			mo["severity"] = severity
		}
	}
	if summary != "" {
		mo["summary"] = summary
	}
	meta := ensureMeta(p)
	meta["is_anomaly"] = true
	if s := toStr(mo["severity"]); s != "" {
		meta["severity"] = s
	}
	ev := map[string]any{"host": payloadHost(p), "severity": toStr(mo["severity"]), "message": summary}
	for k, v := range evidence {
		ev[k] = v
	}
	p.Detections = append(p.Detections, domain.Detection{Label: label, Confidence: 1, Algorithm: "servermon", Evidence: ev})
}

func markNormal(p *FramePayload, summary string) {
	mo := modelOutput(p)
	if b, ok := toBool(mo["is_anomaly"]); ok && b {
		return // 上游已经判定异常，不覆盖
	}
	mo["is_anomaly"] = false
	if _, ok := mo["severity"]; !ok {
		mo["severity"] = "normal"
	}
	if summary != "" {
		if _, ok := mo["summary"]; !ok {
			mo["summary"] = summary
		}
	}
	ensureMeta(p)["is_anomaly"] = mo["is_anomaly"]
}

func severityRank(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical", "fatal", "p1":
		return 4
	case "warning", "warn", "major", "p2":
		return 3
	case "info", "minor", "p3":
		return 2
	case "normal", "ok", "":
		return 0
	}
	return 1
}

// ---------- 状态存储 ----------

type timedSample struct {
	t time.Time
	v float64
}

type serverExtState struct {
	mu       sync.Mutex
	trends   map[string][]timedSample
	logBase  map[string][]float64
	lastSeen map[string]time.Time
	active   map[string]recoveryState
}

type recoveryState struct {
	abnormal bool
	since    time.Time
	severity string
	summary  string
	host     string
}

var extState = &serverExtState{
	trends:   map[string][]timedSample{},
	logBase:  map[string][]float64{},
	lastSeen: map[string]time.Time{},
	active:   map[string]recoveryState{},
}

// ClearServerExtState 停止实例时清理补充节点的状态。
func ClearServerExtState(instanceID string) {
	extState.mu.Lock()
	defer extState.mu.Unlock()
	for _, m := range []map[string][]timedSample{extState.trends} {
		for k := range m {
			if strings.HasPrefix(k, instanceID+"|") {
				delete(m, k)
			}
		}
	}
	for k := range extState.logBase {
		if strings.HasPrefix(k, instanceID+"|") {
			delete(extState.logBase, k)
		}
	}
	for k := range extState.lastSeen {
		if strings.HasPrefix(k, instanceID+"|") {
			delete(extState.lastSeen, k)
		}
	}
	for k := range extState.active {
		if strings.HasPrefix(k, instanceID+"|") {
			delete(extState.active, k)
		}
	}
}

// ---------- 1. trend_forecast 趋势预测 ----------

type TrendForecastNode struct {
	metric        string
	windowSize    int
	threshold     float64
	direction     string // above：预测上升触及上限；below：预测下降触及下限
	horizonSec    float64
	alertWithin   float64
	intervalSec   float64
	minSlopeAbs   float64
}

func (n *TrendForecastNode) Type() string    { return "wm/trend_forecast" }
func (n *TrendForecastNode) New() types.Node { return &TrendForecastNode{} }
func (n *TrendForecastNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.metric = cfgString(cfg, "metric", "")
	n.windowSize = cfgInt(cfg, "window_size", 12)
	if n.windowSize < 2 {
		n.windowSize = 2
	}
	n.threshold = cfgFloat(cfg, "threshold", 90)
	n.direction = strings.ToLower(cfgString(cfg, "direction", "above"))
	n.horizonSec = cfgFloat(cfg, "horizon_sec", 3600)
	n.alertWithin = cfgFloat(cfg, "alert_within_sec", 3600)
	n.intervalSec = cfgFloat(cfg, "sample_interval_sec", 0)
	n.minSlopeAbs = math.Abs(cfgFloat(cfg, "stable_slope", 1e-9))
	return nil
}

// linreg 对 (t 秒, v) 做最小二乘，返回斜率（每秒）与截距。
func linreg(pts []timedSample) (float64, float64) {
	n := float64(len(pts))
	if n < 2 {
		return 0, 0
	}
	t0 := pts[0].t
	var sx, sy, sxx, sxy float64
	for _, p := range pts {
		x := p.t.Sub(t0).Seconds()
		sx += x
		sy += p.v
		sxx += x * x
		sxy += x * p.v
	}
	den := n*sxx - sx*sx
	if math.Abs(den) < 1e-12 {
		return 0, sy / n
	}
	slope := (n*sxy - sx*sy) / den
	intercept := (sy - slope*sx) / n
	return slope, intercept
}

func (n *TrendForecastNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	now := payloadTime(&p)
	items := metricItems(&p)
	results := []map[string]any{}
	bestETA := math.Inf(1)
	var best map[string]any
	already := false
	for _, item := range items {
		key := metricKeyOf(item)
		if n.metric != "" && key != n.metric && toStr(item["query"]) != n.metric {
			continue
		}
		val, ok := toFloat(item["value"])
		if !ok {
			continue
		}
		host := hostOf(item)
		sk := p.InstanceID + "|" + host + "|" + key
		extState.mu.Lock()
		hist := append(extState.trends[sk], timedSample{t: now, v: val})
		if len(hist) > n.windowSize {
			hist = hist[len(hist)-n.windowSize:]
		}
		extState.trends[sk] = hist
		pts := append([]timedSample(nil), hist...)
		extState.mu.Unlock()
		if n.intervalSec > 0 {
			for i := range pts {
				pts[i].t = time.Unix(0, 0).Add(time.Duration(float64(i)*n.intervalSec*float64(time.Second)))
			}
		}
		slope, _ := linreg(pts)
		trend := "stable"
		if slope > n.minSlopeAbs {
			trend = "rising"
		} else if slope < -n.minSlopeAbs {
			trend = "falling"
		}
		forecast := val + slope*n.horizonSec
		eta := -1.0
		reached := false
		if n.direction == "below" {
			if val <= n.threshold {
				reached = true
				eta = 0
			} else if slope < 0 {
				eta = (n.threshold - val) / slope
			}
		} else {
			if val >= n.threshold {
				reached = true
				eta = 0
			} else if slope > 0 {
				eta = (n.threshold - val) / slope
			}
		}
		res := map[string]any{
			"metric": key, "host": host, "value": round3(val), "samples": len(pts),
			"slope_per_sec": math.Round(slope*1e6) / 1e6, "slope_per_hour": round3(slope * 3600),
			"trend": trend, "forecast_value": round3(forecast), "horizon_sec": n.horizonSec,
			"threshold": n.threshold, "eta_sec": -1, "threshold_reached": reached,
		}
		if eta >= 0 && !math.IsInf(eta, 0) {
			res["eta_sec"] = math.Round(eta)
		}
		results = append(results, res)
		if reached {
			already = true
		}
		if eta >= 0 && eta < bestETA {
			bestETA = eta
			best = res
		}
	}
	mo := modelOutput(&p)
	summary := "趋势平稳，预测期内不会触及阈值"
	isAnomaly := false
	if len(results) == 0 {
		summary = "没有可用于趋势预测的指标数据"
		mo["trend"] = "unknown"
		mo["forecast_value"] = nil
		mo["eta_sec"] = -1
	} else {
		pick := best
		if pick == nil {
			pick = results[len(results)-1]
		}
		mo["trend"] = pick["trend"]
		mo["forecast_value"] = pick["forecast_value"]
		mo["eta_sec"] = pick["eta_sec"]
		mo["forecast_metric"] = pick["metric"]
		if best != nil && (already || bestETA <= n.alertWithin) {
			isAnomaly = true
			if already && bestETA == 0 {
				summary = fmt.Sprintf("%s 当前值 %v 已达到阈值 %v", toStr(pick["metric"]), pick["value"], n.threshold)
			} else {
				summary = fmt.Sprintf("%s 按当前趋势约 %.0f 秒后达到阈值 %v（预测值 %v）", toStr(pick["metric"]), bestETA, n.threshold, pick["forecast_value"])
			}
		}
	}
	mo["trend_anomaly"] = isAnomaly
	mo["forecast_items"] = results
	meta["forecast_items"] = results
	meta["trend_forecast_summary"] = summary
	if isAnomaly {
		sev := "warning"
		if already || bestETA <= n.alertWithin/4 {
			sev = "critical"
		}
		markAbnormal(&p, "trend_forecast", sev, summary, map[string]any{"eta_sec": mo["eta_sec"], "forecast_value": mo["forecast_value"], "trend": mo["trend"]})
	}
	finishNode(ctx, msg, &p, "wm/trend_forecast")
}
func (n *TrendForecastNode) Destroy() {}

// ---------- 2. log_anomaly 日志异常识别 ----------

type LogAnomalyNode struct {
	levels      map[string]bool
	keywords    []string
	regex       *regexp.Regexp
	minCount    int
	surgeRatio  float64
	baselineWin int
	criticalCnt int
}

func (n *LogAnomalyNode) Type() string    { return "wm/log_anomaly" }
func (n *LogAnomalyNode) New() types.Node { return &LogAnomalyNode{} }
func (n *LogAnomalyNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.levels = map[string]bool{}
	lv := cfgStrings(cfg, "levels")
	if len(lv) == 0 {
		lv = []string{"error", "fatal"}
	}
	for _, l := range lv {
		n.levels[normLogLevel(l)] = true
	}
	n.keywords = cfgStrings(cfg, "keywords")
	if rx := cfgString(cfg, "regex", ""); rx != "" {
		if re, err := regexp.Compile(rx); err == nil {
			n.regex = re
		}
	}
	n.minCount = cfgInt(cfg, "min_count", 1)
	if n.minCount < 1 {
		n.minCount = 1
	}
	n.surgeRatio = cfgFloat(cfg, "surge_ratio", 3)
	n.baselineWin = cfgInt(cfg, "baseline_window", 10)
	if n.baselineWin < 1 {
		n.baselineWin = 1
	}
	n.criticalCnt = cfgInt(cfg, "critical_count", 10)
	return nil
}

func normLogLevel(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "warning":
		return "warn"
	case "err":
		return "error"
	case "critical", "crit", "panic":
		return "fatal"
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func (n *LogAnomalyNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	logs := payloadLogs(&p)
	matched := []map[string]any{}
	levelHits := map[string]int{}
	keywordHits := map[string]int{}
	fatal := false
	for _, lg := range logs {
		message := toStr(lg["message"])
		level := normLogLevel(toStr(lg["level"]))
		reasons := []string{}
		if n.levels[level] {
			reasons = append(reasons, "level:"+level)
		}
		lower := strings.ToLower(message)
		for _, kw := range n.keywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				reasons = append(reasons, "keyword:"+kw)
				keywordHits[kw]++
			}
		}
		if n.regex != nil && n.regex.MatchString(message) {
			reasons = append(reasons, "regex")
		}
		if len(reasons) == 0 {
			continue
		}
		levelHits[level]++
		if level == "fatal" {
			fatal = true
		}
		cp := map[string]any{}
		for k, v := range lg {
			cp[k] = v
		}
		cp["reasons"] = reasons
		matched = append(matched, cp)
	}
	count := len(matched)
	key := p.InstanceID + "|" + payloadHost(&p)
	extState.mu.Lock()
	base := extState.logBase[key]
	baseline := 0.0
	for _, v := range base {
		baseline += v
	}
	if len(base) > 0 {
		baseline /= float64(len(base))
	}
	base = append(base, float64(count))
	if len(base) > n.baselineWin {
		base = base[len(base)-n.baselineWin:]
	}
	extState.logBase[key] = base
	extState.mu.Unlock()

	surge := false
	ratio := 0.0
	if baseline > 0 {
		ratio = float64(count) / baseline
		surge = ratio >= n.surgeRatio && count >= n.minCount
	}
	isAnomaly := count >= n.minCount || surge
	score := 0.0
	if len(logs) > 0 {
		score = float64(count) / float64(len(logs))
	}
	if surge && ratio > 0 {
		score = math.Max(score, math.Min(1, ratio/10))
	}
	severity := "normal"
	anomalyType := ""
	if isAnomaly {
		severity = "warning"
		anomalyType = "log_error"
		if surge {
			anomalyType = "log_surge"
		}
		if fatal || (n.criticalCnt > 0 && count >= n.criticalCnt) {
			severity = "critical"
		}
	}
	summary := fmt.Sprintf("采集 %d 条日志，命中异常 %d 条", len(logs), count)
	if len(logs) == 0 {
		summary = "本次没有采集到日志"
	}
	if surge {
		summary += fmt.Sprintf("，异常日志数量为基线的 %.1f 倍", ratio)
	}
	mo := modelOutput(&p)
	mo["log_total"] = len(logs)
	mo["log_anomaly_count"] = count
	mo["log_anomaly"] = isAnomaly
	mo["log_surge"] = surge
	mo["log_baseline"] = round3(baseline)
	mo["log_level_hits"] = levelHits
	mo["log_keyword_hits"] = keywordHits
	if isAnomaly {
		mo["anomaly_type"] = anomalyType
		mo["anomaly_score"] = round3(score)
	}
	meta["log_anomaly_items"] = matched
	meta["log_anomaly_count"] = count
	if isAnomaly {
		markAbnormal(&p, "log_anomaly", severity, summary, map[string]any{"log_anomaly_count": count, "anomaly_type": anomalyType})
	} else {
		markNormal(&p, summary)
	}
	mo["log_summary"] = summary
	finishNode(ctx, msg, &p, "wm/log_anomaly")
}
func (n *LogAnomalyNode) Destroy() {}

// ---------- 3. metric_threshold 指标阈值判断 ----------

type thresholdRule struct {
	Metric   string
	Operator string
	Value    float64
	Severity string
}

type MetricThresholdNode struct {
	rules     []thresholdRule
	matchMode string
	minCount  int
}

func (n *MetricThresholdNode) Type() string    { return "wm/metric_threshold" }
func (n *MetricThresholdNode) New() types.Node { return &MetricThresholdNode{} }
func (n *MetricThresholdNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	for _, r := range cfgList(cfg, "rules") {
		v, _ := toFloat(r["threshold"])
		if _, ok := r["threshold"]; !ok {
			v, _ = toFloat(r["value"])
		}
		n.rules = append(n.rules, thresholdRule{
			Metric:   strings.TrimSpace(toStr(r["metric"])),
			Operator: cfgString(r, "operator", ">"),
			Value:    v,
			Severity: cfgString(r, "severity", "warning"),
		})
	}
	if len(n.rules) == 0 {
		if m := cfgString(cfg, "metric", ""); m != "" {
			n.rules = append(n.rules, thresholdRule{Metric: m, Operator: cfgString(cfg, "operator", ">"), Value: cfgFloat(cfg, "threshold", 0), Severity: cfgString(cfg, "severity", "warning")})
		}
	}
	n.matchMode = strings.ToLower(cfgString(cfg, "match_mode", "any"))
	n.minCount = cfgInt(cfg, "min_count", 1)
	return nil
}

func (n *MetricThresholdNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	items := metricItems(&p)
	matched := []map[string]any{}
	rulesHit := map[int]bool{}
	sev := ""
	details := []string{}
	for _, item := range items {
		key := metricKeyOf(item)
		val, ok := toFloat(item["value"])
		if !ok {
			continue
		}
		for i, r := range n.rules {
			if r.Metric != "" && r.Metric != "*" && r.Metric != key && toStr(item["query"]) != r.Metric {
				continue
			}
			if compareValues(val, r.Operator, r.Value) {
				rulesHit[i] = true
				cp := map[string]any{}
				for k, v := range item {
					cp[k] = v
				}
				cp["rule"] = fmt.Sprintf("%s %s %s", r.Metric, r.Operator, toStr(r.Value))
				cp["severity"] = r.Severity
				matched = append(matched, cp)
				if severityRank(r.Severity) > severityRank(sev) {
					sev = r.Severity
				}
				details = append(details, fmt.Sprintf("%s %s=%v %s %v", hostOf(item), key, round3(val), r.Operator, r.Value))
				break
			}
		}
	}
	passed := false
	switch n.matchMode {
	case "all":
		passed = len(n.rules) > 0 && len(rulesHit) == len(n.rules)
	case "count_gte":
		passed = len(matched) >= n.minCount
	default:
		passed = len(matched) > 0
	}
	meta["metric_threshold_passed"] = passed
	meta["metric_threshold_matched"] = matched
	meta["matched_count"] = len(matched)
	mo := modelOutput(&p)
	mo["metric_threshold_passed"] = passed
	mo["threshold_matched_count"] = len(matched)
	if passed {
		summary := "指标超过阈值：" + strings.Join(details, "；")
		mo["anomaly_type"] = "metric_threshold"
		markAbnormal(&p, "metric_threshold", sev, summary, map[string]any{"matched_count": len(matched)})
	} else {
		blockDownstream(&p)
		meta["metric_threshold_detail"] = "没有指标满足阈值规则"
	}
	finishNode(ctx, msg, &p, "wm/metric_threshold")
}
func (n *MetricThresholdNode) Destroy() {}

// ---------- 4. no_data_alert 无数据告警 ----------

type NoDataAlertNode struct {
	sourceField string
	staleSec    float64
	expected    []string
	severity    string
}

func (n *NoDataAlertNode) Type() string    { return "wm/no_data_alert" }
func (n *NoDataAlertNode) New() types.Node { return &NoDataAlertNode{} }
func (n *NoDataAlertNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.sourceField = cfgString(cfg, "source_field", "metrics")
	n.staleSec = cfgFloat(cfg, "stale_sec", 0)
	n.expected = cfgStrings(cfg, "expected_metrics")
	n.severity = cfgString(cfg, "severity", "critical")
	return nil
}

func (n *NoDataAlertNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	now := payloadTime(&p)
	var items []map[string]any
	if n.sourceField == "logs" {
		items = payloadLogs(&p)
	} else {
		items = sourceList(&p, n.sourceField)
	}
	reasons := []string{}
	if len(items) == 0 {
		reasons = append(reasons, "采集结果为空")
	}
	if e := toStr(meta["collect_error"]); e != "" {
		reasons = append(reasons, "采集失败："+e)
	}
	if len(n.expected) > 0 && n.sourceField != "logs" {
		present := map[string]bool{}
		for _, it := range metricItems(&p) {
			present[metricKeyOf(it)] = true
		}
		missing := []string{}
		for _, m := range n.expected {
			if !present[m] {
				missing = append(missing, m)
			}
		}
		if len(missing) > 0 {
			reasons = append(reasons, "指标缺失："+strings.Join(missing, ","))
		}
		meta["missing_metrics"] = missing
	}
	key := p.InstanceID + "|" + payloadHost(&p) + "|" + n.sourceField
	extState.mu.Lock()
	if len(items) > 0 {
		extState.lastSeen[key] = now
	}
	last, seen := extState.lastSeen[key]
	extState.mu.Unlock()
	if n.staleSec > 0 {
		if !seen {
			if len(items) == 0 {
				reasons = append(reasons, "尚未收到任何样本")
			}
		} else if age := now.Sub(last).Seconds(); age > n.staleSec {
			reasons = append(reasons, fmt.Sprintf("已 %.0f 秒没有新样本（阈值 %.0f 秒）", age, n.staleSec))
		}
		if seen {
			meta["last_sample_age_sec"] = round3(now.Sub(last).Seconds())
		}
	}
	noData := len(reasons) > 0
	meta["no_data"] = noData
	meta["no_data_reasons"] = reasons
	mo := modelOutput(&p)
	mo["no_data"] = noData
	if noData {
		summary := "无数据告警：" + strings.Join(reasons, "；")
		mo["anomaly_type"] = "no_data"
		markAbnormal(&p, "no_data", n.severity, summary, map[string]any{"reasons": reasons})
	}
	finishNode(ctx, msg, &p, "wm/no_data_alert")
}
func (n *NoDataAlertNode) Destroy() {}

// ---------- 5. silence_window 静默或维护窗口 ----------

type silenceRange struct {
	Start    string   `json:"start"`
	End      string   `json:"end"`
	Weekdays []string `json:"weekdays"`
	Reason   string   `json:"reason"`
}

type SilenceWindowNode struct {
	ranges      []silenceRange
	timezone    string
	maintenance bool
	dropWhen    bool
}

func (n *SilenceWindowNode) Type() string    { return "wm/silence_window" }
func (n *SilenceWindowNode) New() types.Node { return &SilenceWindowNode{} }
func (n *SilenceWindowNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	if raw, ok := cfg["windows"]; ok && raw != nil {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &n.ranges)
	}
	n.timezone = cfgString(cfg, "timezone", "Asia/Shanghai")
	n.maintenance = cfgBool(cfg, "maintenance", false)
	n.dropWhen = cfgBool(cfg, "suppress", true)
	return nil
}

func parseClock(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func clockMinutes(s string) (int, bool) {
	s = strings.TrimSpace(s)
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil {
		return 0, false
	}
	return h*60 + m, true
}

var weekdayNames = map[string]time.Weekday{"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday, "thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
	"周日": time.Sunday, "周一": time.Monday, "周二": time.Tuesday, "周三": time.Wednesday, "周四": time.Thursday, "周五": time.Friday, "周六": time.Saturday, "0": time.Sunday, "1": time.Monday, "2": time.Tuesday, "3": time.Wednesday, "4": time.Thursday, "5": time.Friday, "6": time.Saturday, "7": time.Sunday}

func weekdayAllowed(list []string, wd time.Weekday) bool {
	if len(list) == 0 {
		return true
	}
	for _, w := range list {
		if d, ok := weekdayNames[strings.ToLower(strings.TrimSpace(w))]; ok && d == wd {
			return true
		}
	}
	return false
}

func (n *SilenceWindowNode) inWindow(now time.Time) (bool, string) {
	loc, err := time.LoadLocation(n.timezone)
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	local := now.In(loc)
	for _, r := range n.ranges {
		if st, ok := parseClock(r.Start); ok {
			en, ok2 := parseClock(r.End)
			if !ok2 {
				continue
			}
			// 绝对时间按配置时区解释（无时区字符串）
			if !strings.Contains(r.Start, "Z") && !strings.Contains(r.Start, "+") {
				st = time.Date(st.Year(), st.Month(), st.Day(), st.Hour(), st.Minute(), st.Second(), 0, loc)
				en = time.Date(en.Year(), en.Month(), en.Day(), en.Hour(), en.Minute(), en.Second(), 0, loc)
			}
			if !local.Before(st) && local.Before(en) {
				return true, r.Reason
			}
			continue
		}
		sm, ok1 := clockMinutes(r.Start)
		em, ok2 := clockMinutes(r.End)
		if !ok1 || !ok2 {
			continue
		}
		cur := local.Hour()*60 + local.Minute()
		wd := local.Weekday()
		if sm <= em {
			if cur >= sm && cur < em && weekdayAllowed(r.Weekdays, wd) {
				return true, r.Reason
			}
		} else { // 跨午夜
			if cur >= sm && weekdayAllowed(r.Weekdays, wd) {
				return true, r.Reason
			}
			if cur < em && weekdayAllowed(r.Weekdays, local.Add(-24*time.Hour).Weekday()) {
				return true, r.Reason
			}
		}
	}
	return false, ""
}

func (n *SilenceWindowNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	silenced := n.maintenance
	reason := ""
	if silenced {
		reason = "维护标记已开启"
	} else if ok, r := n.inWindow(payloadTime(&p)); ok {
		silenced = true
		reason = r
		if reason == "" {
			reason = "处于静默时间段"
		}
	}
	if b, ok := toBool(meta["maintenance"]); ok && b {
		silenced = true
		reason = "载荷携带维护标记"
	}
	meta["silenced"] = silenced
	meta["silence_reason"] = reason
	modelOutput(&p)["silenced"] = silenced
	if silenced && n.dropWhen {
		meta["suppressed_detections"] = len(p.Detections)
		blockDownstream(&p)
	}
	finishNode(ctx, msg, &p, "wm/silence_window")
}
func (n *SilenceWindowNode) Destroy() {}

// ---------- 6. severity_map 告警级别映射 ----------

type severityRule struct {
	Field    string
	Operator string
	Value    any
	Severity string
}

type SeverityMapNode struct {
	rules      []severityRule
	defaultSev string
}

func (n *SeverityMapNode) Type() string    { return "wm/severity_map" }
func (n *SeverityMapNode) New() types.Node { return &SeverityMapNode{} }
func (n *SeverityMapNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	for _, r := range cfgList(cfg, "rules") {
		n.rules = append(n.rules, severityRule{
			Field:    cfgString(r, "field", "anomaly_score"),
			Operator: cfgString(r, "operator", ">="),
			Value:    r["value"],
			Severity: cfgString(r, "severity", "warning"),
		})
	}
	n.defaultSev = cfgString(cfg, "default_severity", "")
	return nil
}

func (n *SeverityMapNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	mapped := ""
	hit := ""
	for _, r := range n.rules {
		actual, ok := lookupParam(&p, r.Field)
		if !ok {
			continue
		}
		if compareValues(actual, r.Operator, r.Value) {
			mapped = r.Severity
			hit = fmt.Sprintf("%s %s %s → %s", r.Field, r.Operator, toStr(r.Value), r.Severity)
			break
		}
	}
	if mapped == "" && n.defaultSev != "" && payloadAbnormal(&p) {
		mapped = n.defaultSev
		hit = "默认级别 " + n.defaultSev
	}
	if mapped != "" {
		mo := modelOutput(&p)
		mo["severity_before_mapping"] = mo["severity"]
		mo["severity"] = mapped
		meta["severity"] = mapped
		for i := range p.Detections {
			if p.Detections[i].Evidence == nil {
				p.Detections[i].Evidence = map[string]any{}
			}
			p.Detections[i].Evidence["severity"] = mapped
		}
	}
	meta["severity_mapping"] = hit
	finishNode(ctx, msg, &p, "wm/severity_map")
}
func (n *SeverityMapNode) Destroy() {}

// ---------- HTTP 发送辅助 ----------

func postJSON(url, method string, body map[string]any, timeoutSec float64) (int, string, error) {
	raw, _ := json.Marshal(body)
	if timeoutSec <= 0 {
		timeoutSec = 5
	}
	hctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec*float64(time.Second)))
	defer cancel()
	if method == "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(hctx, method, url, bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, string(b), nil
}

func rootCauseOf(p *FramePayload) string {
	mo := modelOutput(p)
	for _, k := range []string{"root_cause", "summary"} {
		if s := toStr(mo[k]); s != "" {
			return s
		}
	}
	if p.Metadata != nil {
		if s := toStr(p.Metadata["correlation_summary"]); s != "" {
			return s
		}
	}
	return ""
}

func summaryOf(p *FramePayload) string {
	mo := modelOutput(p)
	if s := toStr(mo["summary"]); s != "" {
		return s
	}
	labels := []string{}
	for _, d := range p.Detections {
		labels = append(labels, d.Label)
	}
	sort.Strings(labels)
	return strings.Join(labels, ",")
}

// ---------- 7. alert_recovery 告警恢复通知 ----------

type AlertRecoveryNode struct {
	url        string
	timeoutSec float64
	minHoldSec float64
}

func (n *AlertRecoveryNode) Type() string    { return "wm/alert_recovery" }
func (n *AlertRecoveryNode) New() types.Node { return &AlertRecoveryNode{} }
func (n *AlertRecoveryNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.url = cfgString(cfg, "endpoint", cfgString(cfg, "webhook_url", ""))
	n.timeoutSec = cfgFloat(cfg, "timeout_sec", 5)
	n.minHoldSec = cfgFloat(cfg, "min_firing_sec", 0)
	return nil
}

func (n *AlertRecoveryNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	host := payloadHost(&p)
	key := p.InstanceID + "|" + host
	now := payloadTime(&p)
	abnormal := payloadAbnormal(&p)
	extState.mu.Lock()
	prev := extState.active[key]
	recovered := prev.abnormal && !abnormal
	if abnormal {
		if !prev.abnormal {
			prev = recoveryState{abnormal: true, since: now, host: host}
		}
		prev.severity = toStr(modelOutput(&p)["severity"])
		prev.summary = summaryOf(&p)
		extState.active[key] = prev
	} else if recovered {
		delete(extState.active, key)
	}
	extState.mu.Unlock()

	meta["alert_state"] = map[bool]string{true: "firing", false: "normal"}[abnormal]
	meta["recovery_sent"] = false
	if !recovered {
		if abnormal {
			meta["recovery_skipped"] = "当前仍处于异常，不发送恢复通知"
		} else {
			meta["recovery_skipped"] = "此前没有未恢复的异常"
		}
		finishNode(ctx, msg, &p, "wm/alert_recovery")
		return
	}
	duration := now.Sub(prev.since).Seconds()
	if n.minHoldSec > 0 && duration < n.minHoldSec {
		meta["recovery_skipped"] = "异常持续时间不足，忽略恢复通知"
		finishNode(ctx, msg, &p, "wm/alert_recovery")
		return
	}
	body := map[string]any{
		"event":        "recovery",
		"status":       "resolved",
		"scene":        "server",
		"instance_id":  p.InstanceID,
		"workflow_id":  p.WorkflowID,
		"device_id":    p.DeviceID,
		"host":         host,
		"severity":     prev.severity,
		"summary":      prev.summary,
		"fired_at":     prev.since.UTC().Format(time.RFC3339),
		"resolved_at":  now.UTC().Format(time.RFC3339),
		"duration_sec": math.Round(duration),
	}
	meta["recovery_event"] = body
	if n.url == "" {
		meta["recovery_skipped"] = "未配置恢复通知地址"
		finishNode(ctx, msg, &p, "wm/alert_recovery")
		return
	}
	status, respBody, err := postJSON(n.url, http.MethodPost, body, n.timeoutSec)
	if err != nil {
		meta["recovery_error"] = err.Error()
	} else {
		meta["recovery_sent"] = status < 400
		meta["recovery_status"] = status
		meta["recovery_response"] = respBody
	}
	finishNode(ctx, msg, &p, "wm/alert_recovery")
}
func (n *AlertRecoveryNode) Destroy() {}

// ---------- 8. ticket_output 工单输出 ----------

type TicketOutputNode struct {
	url           string
	timeoutSec    float64
	onlyWhenAlarm bool
	ticketType    string
	assignee      string
	priority      string
}

func (n *TicketOutputNode) Type() string    { return "wm/ticket_output" }
func (n *TicketOutputNode) New() types.Node { return &TicketOutputNode{} }
func (n *TicketOutputNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.url = cfgString(cfg, "ticket_url", cfgString(cfg, "endpoint", ""))
	n.timeoutSec = cfgFloat(cfg, "timeout_sec", 5)
	n.onlyWhenAlarm = cfgBool(cfg, "only_when_alarm", true)
	n.ticketType = cfgString(cfg, "ticket_type", "incident")
	n.assignee = cfgString(cfg, "assignee", "")
	n.priority = cfgString(cfg, "priority", "")
	return nil
}

func priorityFor(sev string) string {
	switch severityRank(sev) {
	case 4:
		return "P1"
	case 3:
		return "P2"
	case 2:
		return "P3"
	}
	return "P4"
}

func (n *TicketOutputNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	meta["ticket_sent"] = false
	if n.onlyWhenAlarm && !payloadAbnormal(&p) {
		meta["ticket_skipped"] = "上游未产生异常，不创建工单"
		finishNode(ctx, msg, &p, "wm/ticket_output")
		return
	}
	mo := modelOutput(&p)
	sev := toStr(mo["severity"])
	if sev == "" || sev == "normal" {
		sev = toStr(meta["severity"])
	}
	if sev == "" || sev == "normal" {
		sev = "warning"
	}
	priority := n.priority
	if priority == "" {
		priority = priorityFor(sev)
	}
	host := payloadHost(&p)
	summary := summaryOf(&p)
	if summary == "" {
		summary = "服务器监控异常"
	}
	body := map[string]any{
		"ticket_type":  n.ticketType,
		"scene":        "server",
		"title":        fmt.Sprintf("[%s] %s 服务器监控异常", strings.ToUpper(sev), host),
		"host":         host,
		"severity":     sev,
		"priority":     priority,
		"summary":      summary,
		"root_cause":   rootCauseOf(&p),
		"assignee":     n.assignee,
		"instance_id":  p.InstanceID,
		"workflow_id":  p.WorkflowID,
		"device_id":    p.DeviceID,
		"occurred_at":  payloadTime(&p).UTC().Format(time.RFC3339),
		"metrics":      metricItems(&p),
		"model_output": mo,
	}
	if logs := payloadLogs(&p); len(logs) > 0 {
		if len(logs) > 20 {
			logs = logs[len(logs)-20:]
		}
		body["logs"] = logs
	}
	meta["ticket_payload"] = body
	if n.url == "" {
		meta["ticket_skipped"] = "未配置工单地址"
		finishNode(ctx, msg, &p, "wm/ticket_output")
		return
	}
	status, respBody, err := postJSON(n.url, http.MethodPost, body, n.timeoutSec)
	if err != nil {
		meta["ticket_error"] = err.Error()
	} else {
		meta["ticket_sent"] = status < 400
		meta["ticket_status"] = status
		meta["ticket_response"] = respBody
	}
	finishNode(ctx, msg, &p, "wm/ticket_output")
}
func (n *TicketOutputNode) Destroy() {}

