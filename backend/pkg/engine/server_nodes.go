package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rulego/rulego"
	"github.com/rulego/rulego/api/types"

	"workflow-monitor-platform/pkg/domain"
)

// 服务器监控场景节点：时序异常推理、LLM 智能研判、列表条件过滤、模型参数条件判断、
// 持续窗口防抖、故障关联聚合，以及运维回调 / 处置触发。
func init() {
	_ = rulego.Registry.Register(&MetricAnomalyNode{})
	_ = rulego.Registry.Register(&LLMJudgeNode{})
	_ = rulego.Registry.Register(&ListFilterNode{})
	_ = rulego.Registry.Register(&ParamJudgeNode{})
	_ = rulego.Registry.Register(&DurationWindowNode{})
	_ = rulego.Registry.Register(&FaultCorrelateNode{})
	_ = rulego.Registry.Register(&OpsWebhookNode{})
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x)
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		switch strings.ToLower(s) {
		case "true":
			return 1, true
		case "false":
			return 0, true
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	return 0, false
}

func toStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func toBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "yes":
			return true, true
		case "false", "0", "no":
			return false, true
		}
	case float64:
		return x != 0, true
	}
	return false, false
}

func cfgString(c map[string]any, key, def string) string {
	if v, ok := c[key]; ok {
		if s := strings.TrimSpace(toStr(v)); s != "" {
			return s
		}
	}
	return def
}

func cfgFloat(c map[string]any, key string, def float64) float64 {
	if v, ok := c[key]; ok {
		if f, ok := toFloat(v); ok {
			return f
		}
	}
	return def
}

func cfgInt(c map[string]any, key string, def int) int {
	if v, ok := c[key]; ok {
		if f, ok := toFloat(v); ok {
			return int(f)
		}
	}
	return def
}

func cfgBool(c map[string]any, key string, def bool) bool {
	if v, ok := c[key]; ok {
		if b, ok := toBool(v); ok {
			return b
		}
	}
	return def
}

func cfgMap(c types.Configuration) map[string]any {
	out := map[string]any{}
	_ = json.Unmarshal(configToJSON(c), &out)
	return out
}

func payloadTime(p *FramePayload) time.Time {
	if p.TimestampMs > 0 {
		return time.UnixMilli(p.TimestampMs).UTC()
	}
	return time.Now().UTC()
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func normalizeList(v any) []map[string]any {
	switch x := v.(type) {
	case nil:
		return nil
	case map[string]float64:
		m := map[string]any{}
		for k, val := range x {
			m[k] = val
		}
		return normalizeList(m)
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]map[string]any, 0, len(keys))
		for _, k := range keys {
			if m, ok := x[k].(map[string]any); ok {
				cp := map[string]any{}
				for kk, vv := range m {
					cp[kk] = vv
				}
				if _, ok := cp["metric"]; !ok {
					cp["metric"] = k
				}
				out = append(out, cp)
				continue
			}
			out = append(out, map[string]any{"metric": k, "key": k, "label": k, "value": x[k]})
		}
		return out
	case []map[string]any:
		return append([]map[string]any(nil), x...)
	case []any:
		out := make([]map[string]any, 0, len(x))
		for i, it := range x {
			if m, ok := it.(map[string]any); ok {
				out = append(out, m)
				continue
			}
			out = append(out, map[string]any{"index": i, "value": it, "message": toStr(it)})
		}
		return out
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var arr []any
	if json.Unmarshal(b, &arr) == nil {
		return normalizeList(arr)
	}
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		return normalizeList(m)
	}
	return nil
}

func detectionItems(p *FramePayload) []map[string]any {
	out := make([]map[string]any, 0, len(p.Detections))
	for _, d := range p.Detections {
		item := map[string]any{"label": d.Label, "confidence": d.Confidence, "track_id": d.TrackID}
		for k, v := range d.Evidence {
			if _, exists := item[k]; !exists {
				item[k] = v
			}
		}
		out = append(out, item)
	}
	return out
}

// metricItems 取上游指标列表：优先 p.Metadata["metrics"]（map 或 list），否则取检测结果中的数值项。
func metricItems(p *FramePayload) []map[string]any {
	if p.Metadata != nil {
		if items := normalizeList(p.Metadata["metrics"]); len(items) > 0 {
			return items
		}
	}
	out := detectionItems(p)
	for _, item := range out {
		if _, ok := item["value"]; !ok {
			item["value"] = item["confidence"]
		}
		if _, ok := item["metric"]; !ok {
			item["metric"] = item["label"]
		}
	}
	return out
}

func sourceList(p *FramePayload, field string) []map[string]any {
	field = strings.TrimSpace(field)
	if field == "" {
		field = "metrics"
	}
	switch field {
	case "detections":
		return detectionItems(p)
	case "metrics":
		return metricItems(p)
	}
	if p.Metadata != nil {
		if items := normalizeList(p.Metadata[field]); len(items) > 0 {
			return items
		}
		if mo, ok := p.Metadata["model_output"].(map[string]any); ok {
			if items := normalizeList(mo[field]); len(items) > 0 {
				return items
			}
		}
	}
	return nil
}

func itemField(item map[string]any, field string) (any, bool) {
	if field == "" {
		field = "value"
	}
	if v, ok := item[field]; ok {
		return v, true
	}
	switch field {
	case "metric", "metric_key", "key":
		for _, alt := range []string{"metric", "key", "metric_key", "label"} {
			if v, ok := item[alt]; ok {
				return v, true
			}
		}
	case "host":
		for _, alt := range []string{"host", "instance", "device"} {
			if v, ok := item[alt]; ok {
				return v, true
			}
		}
	}
	return nil, false
}

func compareValues(actual any, op string, target any) bool {
	op = strings.TrimSpace(op)
	if op == "" {
		op = ">"
	}
	switch op {
	case "contains":
		return strings.Contains(strings.ToLower(toStr(actual)), strings.ToLower(toStr(target)))
	case "in":
		var options []string
		switch t := target.(type) {
		case []any:
			for _, o := range t {
				options = append(options, strings.TrimSpace(toStr(o)))
			}
		case []string:
			options = append(options, t...)
		default:
			for _, part := range strings.FieldsFunc(toStr(target), func(r rune) bool { return r == ',' || r == '，' }) {
				options = append(options, strings.TrimSpace(part))
			}
		}
		a := strings.TrimSpace(toStr(actual))
		for _, o := range options {
			if strings.EqualFold(a, o) {
				return true
			}
		}
		return false
	}
	af, aok := toFloat(actual)
	tf, tok := toFloat(target)
	_, actualBool := actual.(bool)
	_, targetBool := target.(bool)
	if aok && tok && !actualBool && !targetBool {
		// 布尔与数字混比时仍按数值；纯字符串数字也按数值
		switch op {
		case ">":
			return af > tf
		case ">=":
			return af >= tf
		case "<":
			return af < tf
		case "<=":
			return af <= tf
		case "==", "=":
			return af == tf
		case "!=":
			return af != tf
		}
		return false
	}
	if ab, ok := toBool(actual); ok {
		if tb, ok2 := toBool(target); ok2 && (actualBool || targetBool || isBoolWord(actual) || isBoolWord(target)) {
			switch op {
			case "==", "=":
				return ab == tb
			case "!=":
				return ab != tb
			}
		}
	}
	as := strings.TrimSpace(toStr(actual))
	ts := strings.TrimSpace(toStr(target))
	switch op {
	case "==", "=":
		return strings.EqualFold(as, ts)
	case "!=":
		return !strings.EqualFold(as, ts)
	case ">":
		return as > ts
	case ">=":
		return as >= ts
	case "<":
		return as < ts
	case "<=":
		return as <= ts
	}
	return false
}

func isBoolWord(v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "true" || s == "false"
}

func modelOutput(p *FramePayload) map[string]any {
	meta := ensureMeta(p)
	if mo, ok := meta["model_output"].(map[string]any); ok {
		return mo
	}
	mo := map[string]any{}
	meta["model_output"] = mo
	return mo
}

func blockDownstream(p *FramePayload) {
	p.Detections = nil
	p.Alarms = nil
}

func finishNode(ctx types.RuleContext, msg types.RuleMsg, p *FramePayload, nodeType string) {
	appendPath(p, nodeType)
	encodePayload(&msg, *p)
	msg.Metadata.PutValue("wm_last_node", nodeType)
	ctx.TellSuccess(msg)
}

// ---------- 1. metric_anomaly ----------

type metricWindowStore struct {
	mu   sync.Mutex
	data map[string][]float64
}

var metricWindows = &metricWindowStore{data: map[string][]float64{}}

func (s *metricWindowStore) push(key string, v float64, size int) []float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	hist := append(s.data[key], v)
	if len(hist) > size {
		hist = hist[len(hist)-size:]
	}
	s.data[key] = hist
	return append([]float64(nil), hist...)
}

// ClearServerNodeState 停止实例时清理服务器监控节点状态。
func ClearServerNodeState(instanceID string) {
	metricWindows.mu.Lock()
	for k := range metricWindows.data {
		if strings.HasPrefix(k, instanceID+"|") {
			delete(metricWindows.data, k)
		}
	}
	metricWindows.mu.Unlock()
	durationWindows.Range(func(k, _ any) bool {
		if ks, ok := k.(string); ok && strings.Contains(ks, "|"+instanceID+"|") {
			durationWindows.Delete(k)
		}
		return true
	})
	ClearServerExtState(instanceID)
	clearSlidingState(instanceID)
	correlateStore.Range(func(k, _ any) bool {
		if ks, ok := k.(string); ok && strings.HasPrefix(ks, instanceID+"|") {
			correlateStore.Delete(k)
		}
		return true
	})
}

type MetricAnomalyNode struct {
	method     string
	threshold  float64
	minValue   float64
	maxValue   float64
	hasMin     bool
	hasMax     bool
	windowSize int
}

func (n *MetricAnomalyNode) Type() string    { return "wm/metric_anomaly" }
func (n *MetricAnomalyNode) New() types.Node { return &MetricAnomalyNode{} }
func (n *MetricAnomalyNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.method = strings.ToLower(cfgString(cfg, "method", "zscore"))
	n.threshold = cfgFloat(cfg, "threshold", 0)
	if n.threshold <= 0 {
		if n.method == "pct_change" {
			n.threshold = 30
		} else {
			n.threshold = 2.5
		}
	}
	if v, ok := cfg["min_value"]; ok && strings.TrimSpace(toStr(v)) != "" {
		n.minValue, n.hasMin = toFloat(v)
	}
	if v, ok := cfg["max_value"]; ok && strings.TrimSpace(toStr(v)) != "" {
		n.maxValue, n.hasMax = toFloat(v)
	}
	n.windowSize = cfgInt(cfg, "window_size", 10)
	if n.windowSize < 2 {
		n.windowSize = 2
	}
	return nil
}

func metricKeyOf(item map[string]any) string {
	for _, k := range []string{"metric", "key", "metric_key", "label"} {
		if v, ok := item[k]; ok && strings.TrimSpace(toStr(v)) != "" {
			return strings.TrimSpace(toStr(v))
		}
	}
	return "metric"
}

func hostOf(item map[string]any) string {
	if item == nil {
		return ""
	}
	for _, k := range []string{"host", "instance", "device", "service"} {
		if v, ok := item[k]; ok && strings.TrimSpace(toStr(v)) != "" {
			return strings.TrimSpace(toStr(v))
		}
	}
	return ""
}

func (n *MetricAnomalyNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	items := metricItems(&p)
	results := make([]map[string]any, 0, len(items))
	anomalyCount := 0
	maxScore := 0.0
	summaries := []string{}
	for _, item := range items {
		val, ok := toFloat(item["value"])
		if !ok {
			continue
		}
		key := metricKeyOf(item)
		host := hostOf(item)
		hist := metricWindows.push(p.InstanceID+"|"+host+"|"+key, val, n.windowSize)
		prev := hist[:len(hist)-1]
		anomaly := false
		score := 0.0
		detail := ""
		switch n.method {
		case "pct_change":
			if len(prev) > 0 {
				base := prev[len(prev)-1]
				if base != 0 {
					score = (val - base) / math.Abs(base) * 100
				} else if val != 0 {
					score = 100
				}
				anomaly = math.Abs(score) >= n.threshold
				detail = fmt.Sprintf("%s 环比变化 %.1f%%（阈值 %.1f%%）", key, score, n.threshold)
			}
		case "baseline_range":
			if n.hasMax && val > n.maxValue {
				anomaly = true
				if n.maxValue != 0 {
					score = (val - n.maxValue) / math.Abs(n.maxValue) * 100
				} else {
					score = val - n.maxValue
				}
			}
			if n.hasMin && val < n.minValue {
				anomaly = true
				if n.minValue != 0 {
					score = (n.minValue - val) / math.Abs(n.minValue) * 100
				} else {
					score = n.minValue - val
				}
			}
			detail = fmt.Sprintf("%s=%.4g 超出基线范围", key, val)
		default:
			if len(prev) >= 2 {
				mean := 0.0
				for _, v := range prev {
					mean += v
				}
				mean /= float64(len(prev))
				variance := 0.0
				for _, v := range prev {
					variance += (v - mean) * (v - mean)
				}
				std := math.Sqrt(variance / float64(len(prev)))
				if std > 1e-12 {
					score = (val - mean) / std
				} else if math.Abs(val-mean) > 1e-12 {
					score = math.Copysign(n.threshold*2, val-mean)
				}
				anomaly = math.Abs(score) >= n.threshold
				detail = fmt.Sprintf("%s=%.4g 偏离基线 %.2fσ（阈值 %.2fσ）", key, val, score, n.threshold)
			}
		}
		score = math.Abs(score)
		if score > maxScore {
			maxScore = score
		}
		res := map[string]any{"metric": key, "value": val, "score": round3(score), "is_anomaly": anomaly}
		if host != "" {
			res["host"] = host
		}
		results = append(results, res)
		if anomaly {
			anomalyCount++
			if host != "" {
				detail = host + " " + detail
			}
			summaries = append(summaries, detail)
		}
	}
	isAnomaly := anomalyCount > 0
	severity := "normal"
	if isAnomaly {
		severity = "warning"
		limit := n.threshold * 2
		if n.method == "baseline_range" {
			limit = 50
		}
		if anomalyCount >= 3 || (limit > 0 && maxScore >= limit) {
			severity = "critical"
		}
	}
	summary := "指标正常"
	if isAnomaly {
		summary = fmt.Sprintf("发现 %d 项指标异常：%s", anomalyCount, strings.Join(summaries, "；"))
	} else if len(results) == 0 {
		summary = "没有可判断的指标数据"
	}
	mo := modelOutput(&p)
	mo["is_anomaly"] = isAnomaly
	mo["anomaly_score"] = round3(maxScore)
	mo["severity"] = severity
	mo["anomaly_count"] = anomalyCount
	mo["summary"] = summary
	mo["anomaly_method"] = n.method
	mo["anomaly_items"] = results
	meta["is_anomaly"] = isAnomaly
	meta["anomaly_score"] = round3(maxScore)
	meta["severity"] = severity
	meta["anomaly_count"] = anomalyCount
	meta["summary"] = summary
	finishNode(ctx, msg, &p, "wm/metric_anomaly")
}
func (n *MetricAnomalyNode) Destroy() {}

// ---------- 2. llm_judge LLM 智能研判 ----------

type LLMJudgeNode struct {
	endpoint     string
	apiKey       string
	model        string
	systemPrompt string
	timeoutSec   float64
	fallbackMode string
}

func (n *LLMJudgeNode) Type() string    { return "wm/llm_judge" }
func (n *LLMJudgeNode) New() types.Node { return &LLMJudgeNode{} }
func (n *LLMJudgeNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.endpoint = cfgString(cfg, "endpoint", "")
	n.apiKey = cfgString(cfg, "api_key", "")
	n.model = cfgString(cfg, "model", "")
	n.systemPrompt = cfgString(cfg, "system_prompt", "你是运维告警研判助手。请根据输入的指标列表、日志摘要和上游模型输出，只返回 JSON，字段包括 need_alert、severity、confidence、root_cause、suggestion。")
	n.timeoutSec = cfgFloat(cfg, "timeout_sec", 10)
	if n.timeoutSec <= 0 {
		n.timeoutSec = 10
	}
	n.fallbackMode = strings.ToLower(cfgString(cfg, "fallback_mode", "pass_through"))
	return nil
}

func (n *LLMJudgeNode) fallback(p *FramePayload, reason string) {
	meta := ensureMeta(p)
	meta["llm_judge_fallback"] = n.fallbackMode
	meta["llm_judge_reason"] = reason
	if n.fallbackMode == "block" {
		blockDownstream(p)
		meta["llm_judge_blocked"] = true
	}
}

func extractJSONObject(s string) map[string]any {
	s = strings.TrimSpace(s)
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s[start:end+1]), &out); err != nil {
		return nil
	}
	return out
}

func (n *LLMJudgeNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	if n.endpoint == "" {
		n.fallback(&p, "未配置 LLM endpoint，已按 "+n.fallbackMode+" 降级")
		finishNode(ctx, msg, &p, "wm/llm_judge")
		return
	}
	input := map[string]any{
		"instance_id": p.InstanceID,
		"device_id":   p.DeviceID,
		"metrics":     metricItems(&p),
	}
	if logs, ok := meta["logs"]; ok {
		input["logs"] = logs
	}
	if mo, ok := meta["model_output"]; ok {
		input["model_output"] = mo
	}
	userContent, _ := json.Marshal(input)
	reqBody, _ := json.Marshal(map[string]any{
		"model": n.model,
		"messages": []map[string]string{
			{"role": "system", "content": n.systemPrompt},
			{"role": "user", "content": string(userContent)},
		},
		"temperature": 0,
	})
	httpCtx, cancel := context.WithTimeout(context.Background(), time.Duration(n.timeoutSec*float64(time.Second)))
	defer cancel()
	req, reqErr := http.NewRequestWithContext(httpCtx, http.MethodPost, n.endpoint, bytes.NewReader(reqBody))
	if reqErr != nil {
		n.fallback(&p, "构造 LLM 请求失败："+reqErr.Error())
		finishNode(ctx, msg, &p, "wm/llm_judge")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if n.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+n.apiKey)
	}
	resp, respErr := http.DefaultClient.Do(req)
	if respErr != nil {
		n.fallback(&p, "调用 LLM 失败："+respErr.Error())
		finishNode(ctx, msg, &p, "wm/llm_judge")
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		n.fallback(&p, fmt.Sprintf("LLM 返回 HTTP %d", resp.StatusCode))
		finishNode(ctx, msg, &p, "wm/llm_judge")
		return
	}
	var parsed map[string]any
	var envelope struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(body, &envelope) == nil && len(envelope.Choices) > 0 {
		parsed = extractJSONObject(envelope.Choices[0].Message.Content)
	}
	if parsed == nil {
		parsed = extractJSONObject(string(body))
	}
	if parsed == nil {
		n.fallback(&p, "LLM 返回内容不是可解析的 JSON")
		finishNode(ctx, msg, &p, "wm/llm_judge")
		return
	}
	mo := modelOutput(&p)
	for _, k := range []string{"need_alert", "severity", "confidence", "root_cause", "suggestion"} {
		if v, ok := parsed[k]; ok {
			mo[k] = v
			meta[k] = v
		}
	}
	mo["llm_judged"] = true
	meta["llm_judged"] = true
	delete(meta, "llm_judge_reason")
	finishNode(ctx, msg, &p, "wm/llm_judge")
}
func (n *LLMJudgeNode) Destroy() {}

// ---------- 3. list_filter 列表条件过滤 ----------

type ListFilterNode struct {
	sourceField string
	field       string
	operator    string
	target      any
	matchMode   string
	minCount    int
}

func (n *ListFilterNode) Type() string    { return "wm/list_filter" }
func (n *ListFilterNode) New() types.Node { return &ListFilterNode{} }
func (n *ListFilterNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.sourceField = cfgString(cfg, "source_field", "metrics")
	n.field = cfgString(cfg, "field", "value")
	n.operator = cfgString(cfg, "operator", ">")
	n.target = cfg["target_value"]
	n.matchMode = strings.ToLower(cfgString(cfg, "match_mode", "any"))
	n.minCount = cfgInt(cfg, "min_count", 1)
	if n.minCount < 1 {
		n.minCount = 1
	}
	return nil
}

func (n *ListFilterNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	items := sourceList(&p, n.sourceField)
	matched := make([]map[string]any, 0)
	for _, item := range items {
		v, ok := itemField(item, n.field)
		if !ok {
			continue
		}
		if compareValues(v, n.operator, n.target) {
			matched = append(matched, item)
		}
	}
	passed := false
	switch n.matchMode {
	case "all":
		passed = len(items) > 0 && len(matched) == len(items)
	case "count_gte":
		passed = len(matched) >= n.minCount
	default:
		passed = len(matched) > 0
	}
	meta["matched_items"] = matched
	meta["matched_count"] = len(matched)
	meta["list_total"] = len(items)
	meta["list_filter_passed"] = passed
	mo := modelOutput(&p)
	mo["matched_count"] = len(matched)
	mo["list_filter_passed"] = passed
	if !passed {
		blockDownstream(&p)
	} else if n.sourceField == "detections" {
		keep := map[string]bool{}
		for _, m := range matched {
			keep[toStr(m["label"])+"|"+toStr(m["track_id"])] = true
		}
		kept := make([]domain.Detection, 0, len(matched))
		for _, d := range p.Detections {
			if keep[d.Label+"|"+d.TrackID] {
				kept = append(kept, d)
			}
		}
		p.Detections = kept
	}
	finishNode(ctx, msg, &p, "wm/list_filter")
}
func (n *ListFilterNode) Destroy() {}

// ---------- 4. param_judge 模型参数条件判断 ----------

type judgeRule struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    any    `json:"value"`
}

type ParamJudgeNode struct {
	logic string
	rules []judgeRule
}

func (n *ParamJudgeNode) Type() string    { return "wm/param_judge" }
func (n *ParamJudgeNode) New() types.Node { return &ParamJudgeNode{} }
func (n *ParamJudgeNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.logic = strings.ToUpper(cfgString(cfg, "logic", "AND"))
	if raw, ok := cfg["rules"]; ok {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &n.rules)
	}
	return nil
}

func lookupParam(p *FramePayload, field string) (any, bool) {
	field = strings.TrimSpace(field)
	if field == "" {
		return nil, false
	}
	if p.Metadata != nil {
		if mo, ok := p.Metadata["model_output"].(map[string]any); ok {
			if v, ok := mo[field]; ok {
				return v, true
			}
		}
		if v, ok := p.Metadata[field]; ok {
			return v, true
		}
	}
	switch field {
	case "detection_count":
		return float64(len(p.Detections)), true
	case "roi_open":
		return p.ROIOpen, true
	}
	return nil, false
}

func (n *ParamJudgeNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	rules := make([]judgeRule, 0, len(n.rules))
	for _, r := range n.rules {
		if strings.TrimSpace(r.Field) != "" {
			rules = append(rules, r)
		}
	}
	isOr := n.logic == "OR"
	passed := !isOr
	if len(rules) == 0 {
		passed = true
	}
	hit := []string{}
	miss := []string{}
	for _, r := range rules {
		actual, ok := lookupParam(&p, r.Field)
		res := ok && compareValues(actual, r.Operator, r.Value)
		desc := fmt.Sprintf("%s %s %s（实际 %s）", r.Field, r.Operator, toStr(r.Value), toStr(actual))
		if !ok {
			desc = fmt.Sprintf("%s 缺失", r.Field)
		}
		if res {
			hit = append(hit, desc)
		} else {
			miss = append(miss, desc)
		}
		if isOr {
			passed = passed || res
		} else {
			passed = passed && res
		}
	}
	meta["param_judge_passed"] = passed
	switch {
	case len(rules) == 0:
		meta["param_judge_detail"] = "未配置规则，默认放行"
	case passed:
		meta["param_judge_detail"] = "命中规则：" + strings.Join(hit, "；")
	default:
		meta["param_judge_detail"] = "未满足规则：" + strings.Join(miss, "；")
	}
	if !passed {
		blockDownstream(&p)
	}
	finishNode(ctx, msg, &p, "wm/param_judge")
}
func (n *ParamJudgeNode) Destroy() {}

// ---------- 命中判定 ----------

func payloadAnomaly(p *FramePayload) bool {
	if p.Metadata == nil {
		return false
	}
	if mo, ok := p.Metadata["model_output"].(map[string]any); ok {
		if b, ok := toBool(mo["is_anomaly"]); ok && b {
			return true
		}
		if b, ok := toBool(mo["need_alert"]); ok && b {
			return true
		}
	}
	return false
}

// payloadHit 判断本次载荷是否处于命中/异常状态。
func payloadHit(p *FramePayload) bool {
	if p.Metadata != nil {
		for _, k := range []string{"param_judge_passed", "list_filter_passed", "duration_window_passed"} {
			if v, ok := p.Metadata[k]; ok {
				if b, ok := toBool(v); ok && !b {
					return false
				}
			}
		}
	}
	if p.Metadata != nil {
		if b, ok := toBool(p.Metadata["list_filter_passed"]); ok && b {
			return true
		}
	}
	return len(p.Detections) > 0 || payloadAnomaly(p)
}

func groupKeyOf(p *FramePayload, groupBy string) string {
	base := p.InstanceID
	if groupBy == "" || groupBy == "instance_id" {
		return base
	}
	if p.Metadata != nil {
		if v, ok := p.Metadata[groupBy]; ok && toStr(v) != "" {
			return base + "|" + toStr(v)
		}
	}
	for _, d := range p.Detections {
		if v, ok := d.Evidence[groupBy]; ok && toStr(v) != "" {
			return base + "|" + toStr(v)
		}
	}
	if groupBy == "host" && p.DeviceID != "" {
		return base + "|" + p.DeviceID
	}
	return base
}

// ---------- 5. duration_window 持续窗口 / 防抖 ----------

type windowState struct {
	count   int
	firstMs int64
}

var durationWindows sync.Map
var durationWindowsMu sync.Mutex

type DurationWindowNode struct {
	minConsecutive int
	minDurationSec float64
	groupBy        string
}

func (n *DurationWindowNode) Type() string    { return "wm/duration_window" }
func (n *DurationWindowNode) New() types.Node { return &DurationWindowNode{} }
func (n *DurationWindowNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.minConsecutive = cfgInt(cfg, "min_consecutive", 3)
	if n.minConsecutive < 1 {
		n.minConsecutive = 1
	}
	n.minDurationSec = cfgFloat(cfg, "min_duration_sec", 0)
	n.groupBy = cfgString(cfg, "group_by", "")
	return nil
}

func (n *DurationWindowNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	key := n.Type() + "|" + groupKeyOf(&p, n.groupBy) + "|"
	nowMs := payloadTime(&p).UnixMilli()
	hit := payloadHit(&p)
	durationWindowsMu.Lock()
	stAny, _ := durationWindows.LoadOrStore(key, &windowState{})
	st := stAny.(*windowState)
	if !hit {
		st.count = 0
		st.firstMs = 0
	} else {
		if st.count == 0 {
			st.firstMs = nowMs
		}
		st.count++
	}
	count := st.count
	durSec := 0.0
	if hit && st.firstMs > 0 {
		durSec = float64(nowMs-st.firstMs) / 1000
	}
	durationWindowsMu.Unlock()
	passed := hit && count >= n.minConsecutive && durSec >= n.minDurationSec
	meta["duration_window_hit"] = hit
	meta["duration_window_count"] = count
	meta["duration_window_sec"] = round3(durSec)
	meta["duration_window_passed"] = passed
	if !passed {
		blockDownstream(&p)
	}
	finishNode(ctx, msg, &p, "wm/duration_window")
}
func (n *DurationWindowNode) Destroy() {}

// ---------- 6. fault_correlate 故障关联 / 告警聚合 ----------

type correlateEvent struct {
	atMs   int64
	target string
	label  string
}

var correlateStore sync.Map

type correlateBucket struct {
	mu     sync.Mutex
	events []correlateEvent
}

type FaultCorrelateNode struct {
	windowSec float64
	groupBy   string
	dedup     bool
}

func (n *FaultCorrelateNode) Type() string    { return "wm/fault_correlate" }
func (n *FaultCorrelateNode) New() types.Node { return &FaultCorrelateNode{} }
func (n *FaultCorrelateNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.windowSec = cfgFloat(cfg, "window_sec", 60)
	if n.windowSec <= 0 {
		n.windowSec = 60
	}
	n.groupBy = cfgString(cfg, "group_by", "host")
	n.dedup = cfgBool(cfg, "dedup", true)
	return nil
}

func (n *FaultCorrelateNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	nowMs := payloadTime(&p).UnixMilli()
	bucketAny, _ := correlateStore.LoadOrStore(p.InstanceID+"|"+n.groupBy, &correlateBucket{})
	bucket := bucketAny.(*correlateBucket)

	fresh := []correlateEvent{}
	if payloadHit(&p) {
		for _, d := range p.Detections {
			target := ""
			if v, ok := d.Evidence[n.groupBy]; ok {
				target = toStr(v)
			}
			if target == "" {
				target = hostOf(d.Evidence)
			}
			if target == "" {
				target = p.DeviceID
			}
			fresh = append(fresh, correlateEvent{atMs: nowMs, target: target, label: d.Label})
		}
		if len(p.Detections) == 0 {
			items := metricItems(&p)
			if mo, ok := meta["model_output"].(map[string]any); ok {
				if ai := normalizeList(mo["anomaly_items"]); len(ai) > 0 {
					items = ai
				}
			}
			for _, item := range items {
				if b, ok := toBool(item["is_anomaly"]); ok && !b {
					continue
				}
				target := toStr(item[n.groupBy])
				if target == "" {
					target = hostOf(item)
				}
				if target == "" {
					target = p.DeviceID
				}
				fresh = append(fresh, correlateEvent{atMs: nowMs, target: target, label: metricKeyOf(item)})
			}
		}
	}

	bucket.mu.Lock()
	cutoff := nowMs - int64(n.windowSec*1000)
	kept := make([]correlateEvent, 0, len(bucket.events))
	for _, e := range bucket.events {
		if e.atMs >= cutoff {
			kept = append(kept, e)
		}
	}
	for _, e := range fresh {
		dupIdx := -1
		if n.dedup {
			for i, old := range kept {
				if old.target == e.target && old.label == e.label {
					dupIdx = i
					break
				}
			}
		}
		if dupIdx >= 0 {
			kept[dupIdx].atMs = e.atMs
			continue
		}
		kept = append(kept, e)
	}
	bucket.events = kept
	snapshot := append([]correlateEvent(nil), kept...)
	bucket.mu.Unlock()

	targets := []string{}
	seen := map[string]bool{}
	labelCount := map[string]int{}
	for _, e := range snapshot {
		if e.target != "" && !seen[e.target] {
			seen[e.target] = true
			targets = append(targets, e.target)
		}
		labelCount[e.label]++
	}
	sort.Strings(targets)
	rootLabel := ""
	rootN := 0
	labels := make([]string, 0, len(labelCount))
	for l := range labelCount {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	for _, l := range labels {
		if labelCount[l] > rootN {
			rootN = labelCount[l]
			rootLabel = l
		}
	}
	summary := "时间窗内没有异常"
	if len(snapshot) > 0 {
		summary = fmt.Sprintf("%.0f 秒内聚合 %d 条异常，涉及 %d 个 %s", n.windowSec, len(snapshot), len(targets), n.groupBy)
		if rootLabel != "" {
			summary += fmt.Sprintf("；最常见异常 %s（%d 次）", rootLabel, rootN)
		}
	}
	if mo, ok := meta["model_output"].(map[string]any); ok {
		if rc := strings.TrimSpace(toStr(mo["root_cause"])); rc != "" {
			summary += "；模型研判根因：" + rc
		}
	}
	meta["correlated_count"] = len(snapshot)
	meta["affected_targets"] = targets
	meta["correlation_summary"] = summary
	meta["correlation_root_label"] = rootLabel
	mo := modelOutput(&p)
	mo["correlated_count"] = len(snapshot)
	mo["affected_targets"] = targets
	finishNode(ctx, msg, &p, "wm/fault_correlate")
}
func (n *FaultCorrelateNode) Destroy() {}

// ---------- 7. ops_webhook 运维回调 / 处置触发 ----------

type OpsWebhookNode struct {
	url           string
	method        string
	action        string
	template      string
	includeModel  bool
	timeoutSec    float64
	onlyWhenAlarm bool
}

func (n *OpsWebhookNode) Type() string    { return "wm/ops_webhook" }
func (n *OpsWebhookNode) New() types.Node { return &OpsWebhookNode{} }
func (n *OpsWebhookNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.url = cfgString(cfg, "webhook_url", cfgString(cfg, "url", ""))
	n.method = strings.ToUpper(cfgString(cfg, "method", "POST"))
	if n.method != http.MethodPut {
		n.method = http.MethodPost
	}
	n.action = cfgString(cfg, "action", "notify_im")
	n.template = cfgString(cfg, "template", "")
	n.includeModel = cfgBool(cfg, "include_model_output", true)
	n.timeoutSec = cfgFloat(cfg, "timeout_sec", 5)
	if n.timeoutSec <= 0 {
		n.timeoutSec = 5
	}
	n.onlyWhenAlarm = cfgBool(cfg, "only_when_alarm", true)
	return nil
}

func renderTemplate(tpl string, vars map[string]any) string {
	out := tpl
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{{"+k+"}}", toStr(v))
		out = strings.ReplaceAll(out, "{{ "+k+" }}", toStr(v))
	}
	return out
}

func (n *OpsWebhookNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	meta["ops_action"] = n.action
	if n.url == "" {
		meta["ops_webhook_skipped"] = "未配置 Webhook URL"
		finishNode(ctx, msg, &p, "wm/ops_webhook")
		return
	}
	if n.onlyWhenAlarm && !payloadHit(&p) {
		meta["ops_webhook_skipped"] = "上游未产生异常，未触发处置"
		finishNode(ctx, msg, &p, "wm/ops_webhook")
		return
	}
	body := map[string]any{
		"action":       n.action,
		"instance_id":  p.InstanceID,
		"workflow_id":  p.WorkflowID,
		"device_id":    p.DeviceID,
		"timestamp_ms": p.TimestampMs,
		"scene":        "server",
		"metrics":      metricItems(&p),
		"anomalies":    detectionItems(&p),
	}
	vars := map[string]any{"action": n.action, "instance_id": p.InstanceID, "device_id": p.DeviceID}
	if mo, ok := meta["model_output"].(map[string]any); ok {
		if n.includeModel {
			body["model_output"] = mo
		}
		for k, v := range mo {
			vars[k] = v
		}
	}
	for _, k := range []string{"correlation_summary", "matched_count", "affected_targets"} {
		if v, ok := meta[k]; ok {
			body[k] = v
			vars[k] = v
		}
	}
	if n.template != "" {
		body["message"] = renderTemplate(n.template, vars)
	}
	raw, _ := json.Marshal(body)
	httpCtx, cancel := context.WithTimeout(context.Background(), time.Duration(n.timeoutSec*float64(time.Second)))
	defer cancel()
	req, reqErr := http.NewRequestWithContext(httpCtx, n.method, n.url, bytes.NewReader(raw))
	if reqErr != nil {
		meta["ops_webhook_ok"] = false
		meta["ops_webhook_error"] = reqErr.Error()
		finishNode(ctx, msg, &p, "wm/ops_webhook")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp, respErr := http.DefaultClient.Do(req)
	meta["ops_webhook_elapsed_ms"] = time.Since(start).Milliseconds()
	if respErr != nil {
		meta["ops_webhook_ok"] = false
		meta["ops_webhook_error"] = respErr.Error()
		finishNode(ctx, msg, &p, "wm/ops_webhook")
		return
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	meta["ops_webhook_status"] = resp.StatusCode
	meta["ops_webhook_ok"] = resp.StatusCode < 400
	meta["ops_webhook_response"] = string(respBody)
	finishNode(ctx, msg, &p, "wm/ops_webhook")
}
func (n *OpsWebhookNode) Destroy() {}
