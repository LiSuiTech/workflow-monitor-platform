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
	"strings"
	"sync"
	"time"

	"github.com/rulego/rulego"
	"github.com/rulego/rulego/api/types"
	rulegoengine "github.com/rulego/rulego/engine"
)

func init() {
	_ = rulego.Registry.Register(&SlidingWindowAggNode{})
	_ = rulego.Registry.Register(&MultiRuleNode{})
	_ = rulego.Registry.Register(&VLLMJudgeNode{})
	_ = rulego.Registry.Register(&PromptCallNode{})
}

// ===================== 模型库解析（本地部署 / API 请求） =====================

// ModelEndpoint 描述模型库中一个模型（或算法绑定的模型）的接入方式。
type ModelEndpoint struct {
	ModelID      string `json:"model_id"`
	ModelName    string `json:"model_name"`
	AlgorithmID  string `json:"algorithm_id,omitempty"`
	Algorithm    string `json:"algorithm_name,omitempty"`
	AccessMode   string `json:"access_mode"` // local / api
	Framework    string `json:"framework,omitempty"`
	Protocol     string `json:"protocol,omitempty"`
	Endpoint     string `json:"endpoint,omitempty"`
	ServedModel  string `json:"served_model,omitempty"`
	APIKey       string `json:"-"`
	Enabled      bool   `json:"enabled"`
	DeployStatus string `json:"deploy_status,omitempty"`
	ResolveError string `json:"resolve_error,omitempty"`
}

// ModelResolver 由运行时注入，从模型库读取模型接入配置。
type ModelResolver func(kind, id string) (*ModelEndpoint, error)

var (
	modelResolverMu sync.RWMutex
	modelResolver   ModelResolver
)

func SetModelResolver(r ModelResolver) {
	modelResolverMu.Lock()
	modelResolver = r
	modelResolverMu.Unlock()
}

func resolveModelEndpoint(kind, id string) (*ModelEndpoint, error) {
	modelResolverMu.RLock()
	r := modelResolver
	modelResolverMu.RUnlock()
	if r == nil {
		return nil, fmt.Errorf("运行时未接入模型库")
	}
	return r(kind, id)
}

// chatCompletionsURL 规范化 OpenAI 兼容地址。
func chatCompletionsURL(base string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if b == "" {
		return ""
	}
	if strings.HasSuffix(b, "/chat/completions") {
		return b
	}
	if strings.HasSuffix(b, "/v1") {
		return b + "/chat/completions"
	}
	return b + "/v1/chat/completions"
}

type chatResult struct {
	Status  int
	Content string
	Elapsed time.Duration
}

func callChatCompletions(ep *ModelEndpoint, systemPrompt, userContent string, timeoutSec float64) (chatResult, error) {
	var res chatResult
	url := chatCompletionsURL(ep.Endpoint)
	if url == "" {
		return res, fmt.Errorf("模型「%s」未配置服务地址", ep.ModelName)
	}
	if timeoutSec <= 0 {
		timeoutSec = 15
	}
	body, _ := json.Marshal(map[string]any{
		"model": ep.ServedModel,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userContent},
		},
		"temperature": 0,
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec*float64(time.Second)))
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return res, err
	}
	req.Header.Set("Content-Type", "application/json")
	if ep.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	}
	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	res.Elapsed = time.Since(start)
	if err != nil {
		return res, fmt.Errorf("请求 %s 失败：%s", url, sanitizeErr(err))
	}
	defer resp.Body.Close()
	res.Status = resp.StatusCode
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return res, fmt.Errorf("模型服务返回 HTTP %d", resp.StatusCode)
	}
	var envelope struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &envelope) == nil && len(envelope.Choices) > 0 {
		res.Content = envelope.Choices[0].Message.Content
	} else {
		res.Content = string(raw)
	}
	return res, nil
}

func sanitizeErr(err error) string {
	s := err.Error()
	if i := strings.Index(s, "Bearer "); i >= 0 {
		s = s[:i] + "Bearer ***"
	}
	return s
}

// checkCallable 判断模型是否可以发起 OpenAI 兼容调用，返回失败原因。
func checkCallable(ep *ModelEndpoint) string {
	if ep == nil {
		return "模型不存在"
	}
	if !ep.Enabled {
		return "模型「" + ep.ModelName + "」已停用"
	}
	if ep.ResolveError != "" {
		return ep.ResolveError
	}
	if ep.AccessMode == "local" {
		if ep.Protocol != "openai" {
			return "本地部署模型「" + ep.ModelName + "」不是 OpenAI 兼容（vLLM）服务，无法用于提示词/研判调用"
		}
		if ep.DeployStatus != "running" {
			return "本地部署模型「" + ep.ModelName + "」未运行（状态：" + statusText(ep.DeployStatus) + "）"
		}
	}
	if strings.TrimSpace(ep.Endpoint) == "" {
		return "模型「" + ep.ModelName + "」未配置服务地址，未接入"
	}
	return ""
}

func statusText(s string) string {
	if s == "" {
		return "未部署"
	}
	return s
}

// ===================== 滑动窗口聚合 =====================

type winSample struct {
	ts time.Time
	v  float64
}

var (
	slidingMu    sync.Mutex
	slidingStore = map[string][]winSample{} // instance|group -> samples
)

func clearSlidingState(instanceID string) {
	slidingMu.Lock()
	defer slidingMu.Unlock()
	for k := range slidingStore {
		if strings.HasPrefix(k, instanceID+"|") {
			delete(slidingStore, k)
		}
	}
}

type SlidingWindowAggNode struct {
	groupBy     string
	windowType  string
	windowSec   float64
	windowSize  int
	valueField  string
	exceedOp    string
	exceedValue float64
	hasExceed   bool
}

func (n *SlidingWindowAggNode) Type() string    { return "wm/sliding_window_agg" }
func (n *SlidingWindowAggNode) New() types.Node { return &SlidingWindowAggNode{} }
func (n *SlidingWindowAggNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.groupBy = cfgString(cfg, "group_by", "host_metric")
	n.windowType = cfgString(cfg, "window_type", "count")
	n.windowSec = cfgFloat(cfg, "window_sec", 300)
	n.windowSize = cfgInt(cfg, "window_size", 10)
	if n.windowSize <= 0 {
		n.windowSize = 10
	}
	n.valueField = cfgString(cfg, "value_field", "value")
	n.exceedOp = cfgString(cfg, "exceed_operator", "")
	if v, ok := cfg["exceed_value"]; ok && toStr(v) != "" {
		if f, ok2 := toFloat(v); ok2 {
			n.exceedValue = f
			n.hasExceed = n.exceedOp != ""
		}
	}
	return nil
}

func sanitizeKey(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r > 127 {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	return b.String()
}

func (n *SlidingWindowAggNode) groupOf(item map[string]any) (string, string, string, string) {
	host, _ := itemField(item, "host")
	svc, _ := item["service"]
	metric, _ := itemField(item, "metric")
	h, s, m := toStr(host), toStr(svc), toStr(metric)
	switch n.groupBy {
	case "host":
		return h, h, s, m
	case "service":
		return s, h, s, m
	case "metric":
		return m, h, s, m
	}
	return h + "|" + m, h, s, m
}

func (n *SlidingWindowAggNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	now := payloadTime(&p)
	items := metricItems(&p)
	if len(items) == 0 {
		if logs := payloadLogs(&p); len(logs) > 0 {
			items = logs
		}
	}
	type grp struct {
		host, svc, metric string
		vals              []float64
	}
	order := []string{}
	groups := map[string]*grp{}
	slidingMu.Lock()
	for _, it := range items {
		raw, ok := itemField(it, n.valueField)
		if !ok {
			raw, ok = it["count"]
		}
		v, vok := toFloat(raw)
		if !ok || !vok {
			continue
		}
		key, h, s, m := n.groupOf(it)
		sk := p.InstanceID + "|" + key
		arr := append(slidingStore[sk], winSample{ts: now, v: v})
		if n.windowType == "time" {
			cut := now.Add(-time.Duration(n.windowSec * float64(time.Second)))
			i := 0
			for i < len(arr) && arr[i].ts.Before(cut) {
				i++
			}
			arr = arr[i:]
		} else if len(arr) > n.windowSize {
			arr = arr[len(arr)-n.windowSize:]
		}
		if len(arr) > 5000 {
			arr = arr[len(arr)-5000:]
		}
		slidingStore[sk] = arr
		g, exists := groups[key]
		if !exists {
			g = &grp{host: h, svc: s, metric: m}
			groups[key] = g
			order = append(order, key)
		}
		g.vals = g.vals[:0]
		for _, smp := range arr {
			g.vals = append(g.vals, smp.v)
		}
		// 持续超标时长：从窗口末尾向前连续超标的起点
		if n.hasExceed {
			startIdx := len(arr)
			for i := len(arr) - 1; i >= 0; i-- {
				if compareValues(arr[i].v, n.exceedOp, n.exceedValue) {
					startIdx = i
				} else {
					break
				}
			}
			it["__exceed_sec"] = 0.0
			if startIdx < len(arr) {
				it["__exceed_sec"] = arr[len(arr)-1].ts.Sub(arr[startIdx].ts).Seconds()
			}
			g.metric = m
		}
		if n.hasExceed {
			if _, ok := groups[key]; ok {
				_ = it
			}
		}
	}
	// 计算超标时长需要样本时间，单独再算一次
	exceed := map[string]float64{}
	counts := map[string]int{}
	for _, key := range order {
		// 找到该组存储
		var sk string
		for k := range slidingStore {
			if k == p.InstanceID+"|"+key {
				sk = k
			}
		}
		arr := slidingStore[sk]
		counts[key] = len(arr)
		if n.hasExceed && len(arr) > 0 {
			startIdx := len(arr)
			for i := len(arr) - 1; i >= 0; i-- {
				if compareValues(arr[i].v, n.exceedOp, n.exceedValue) {
					startIdx = i
				} else {
					break
				}
			}
			if startIdx < len(arr) {
				exceed[key] = arr[len(arr)-1].ts.Sub(arr[startIdx].ts).Seconds()
			}
		}
	}
	slidingMu.Unlock()

	out := make([]map[string]any, 0, len(order))
	mo := modelOutput(&p)
	for _, key := range order {
		g := groups[key]
		if len(g.vals) == 0 {
			continue
		}
		sum, mx, mn := 0.0, g.vals[0], g.vals[0]
		for _, v := range g.vals {
			sum += v
			mx = math.Max(mx, v)
			mn = math.Min(mn, v)
		}
		avg := sum / float64(len(g.vals))
		first, last := g.vals[0], g.vals[len(g.vals)-1]
		rate := last - first
		if first != 0 {
			rate = (last - first) / math.Abs(first) * 100
		}
		row := map[string]any{
			"group": key, "host": g.host, "service": g.svc, "metric": g.metric,
			"count": len(g.vals), "avg": round3(avg), "max": round3(mx), "min": round3(mn),
			"first": round3(first), "last": round3(last), "change_rate": round3(rate),
			"exceed_sec": round3(exceed[key]),
		}
		out = append(out, row)
		mk := sanitizeKey(g.metric)
		if mk != "" {
			for _, f := range []string{"avg", "max", "min", "last", "change_rate", "exceed_sec"} {
				mo[mk+"_"+f] = row[f]
				meta[mk+"_"+f] = row[f]
			}
			low := strings.ToLower(g.metric)
			alias := ""
			switch {
			case strings.Contains(low, "mem"):
				alias = "memory"
			case strings.Contains(low, "temp"):
				alias = "temperature"
			case strings.Contains(low, "cpu"):
				alias = "cpu"
			case strings.Contains(low, "disk") || strings.Contains(low, "filesystem"):
				alias = "disk"
			}
			if alias != "" && alias != mk {
				for _, f := range []string{"avg", "max", "min", "last", "change_rate", "exceed_sec"} {
					mo[alias+"_"+f] = row[f]
					meta[alias+"_"+f] = row[f]
				}
			}
		}
	}
	meta["window_aggregates"] = out
	mo["window_aggregates"] = out
	meta["window_group_count"] = len(out)
	if len(out) > 0 {
		for _, f := range []string{"avg", "max", "min", "last", "change_rate", "exceed_sec"} {
			mo["agg_"+f] = out[0][f]
			meta["agg_"+f] = out[0][f]
		}
	}
	mo["sliding_window"] = map[string]any{"group_by": n.groupBy, "window_type": n.windowType, "window_size": n.windowSize, "window_sec": n.windowSec}
	finishNode(ctx, msg, &p, "wm/sliding_window_agg")
}
func (n *SlidingWindowAggNode) Destroy() {}

// ===================== 多规则判断 / 按规则分流 =====================

type ruleCondition struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    any    `json:"value"`
	ValueTo  any    `json:"value_to"`
}

type multiRule struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Priority   int             `json:"priority"`
	Logic      string          `json:"logic"`
	Action     string          `json:"action"`
	Conditions []ruleCondition `json:"conditions"`
}

func RuleHandle(id string) string { return "rule_" + sanitizeKey(id) }

type MultiRuleNode struct {
	matchMode string
	rules     []multiRule
}

func (n *MultiRuleNode) Type() string    { return "wm/multi_rule" }
func (n *MultiRuleNode) New() types.Node { return &MultiRuleNode{} }
func (n *MultiRuleNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.matchMode = cfgString(cfg, "match_mode", "highest")
	n.rules = nil
	for i, raw := range cfgList(cfg, "rules") {
		b, _ := json.Marshal(raw)
		var r multiRule
		_ = json.Unmarshal(b, &r)
		if r.ID == "" {
			r.ID = fmt.Sprintf("r%d", i+1)
		}
		if r.Logic == "" {
			r.Logic = "AND"
		}
		n.rules = append(n.rules, r)
	}
	return nil
}

func evalCondition(p *FramePayload, c ruleCondition) (bool, string) {
	actual, ok := lookupParam(p, c.Field)
	if !ok {
		// 也允许引用指标列表中的字段（取第一项）
		for _, it := range metricItems(p) {
			if v, ok2 := it[c.Field]; ok2 {
				actual, ok = v, true
				break
			}
		}
	}
	if !ok {
		return false, c.Field + " 缺失"
	}
	op := strings.TrimSpace(c.Operator)
	var res bool
	if op == "between" || op == "区间" {
		res = compareValues(actual, ">=", c.Value) && compareValues(actual, "<=", c.ValueTo)
		return res, fmt.Sprintf("%s 在区间 [%s, %s]（实际 %s）", c.Field, toStr(c.Value), toStr(c.ValueTo), toStr(actual))
	}
	res = compareValues(actual, op, c.Value)
	return res, fmt.Sprintf("%s %s %s（实际 %s）", c.Field, op, toStr(c.Value), toStr(actual))
}

func (n *MultiRuleNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	rules := append([]multiRule(nil), n.rules...)
	sort.SliceStable(rules, func(i, j int) bool { return rules[i].Priority > rules[j].Priority })
	type rr struct {
		r       multiRule
		hit     bool
		details []string
	}
	results := []rr{}
	matched := []multiRule{}
	evals := []map[string]any{}
	for _, r := range rules {
		isOr := strings.EqualFold(r.Logic, "OR")
		hit := !isOr
		if len(r.Conditions) == 0 {
			hit = false
		}
		details := []string{}
		for _, c := range r.Conditions {
			if strings.TrimSpace(c.Field) == "" {
				continue
			}
			ok, d := evalCondition(&p, c)
			details = append(details, d)
			if isOr {
				hit = hit || ok
			} else {
				hit = hit && ok
			}
		}
		results = append(results, rr{r, hit, details})
		evals = append(evals, map[string]any{"id": r.ID, "name": r.Name, "priority": r.Priority, "matched": hit, "details": details, "handle": RuleHandle(r.ID)})
		if hit {
			matched = append(matched, r)
		}
	}
	routes := []string{}
	names := []string{}
	if len(matched) == 0 {
		routes = append(routes, "default")
	} else if n.matchMode == "all" {
		for _, r := range matched {
			routes = append(routes, RuleHandle(r.ID))
			names = append(names, r.Name)
		}
	} else {
		routes = append(routes, RuleHandle(matched[0].ID))
		names = append(names, matched[0].Name)
	}
	meta["rule_evaluations"] = evals
	meta["matched_rule_names"] = names
	meta["routed_handles"] = routes
	mo := modelOutput(&p)
	mo["matched_rule_names"] = names
	mo["routed_handles"] = routes
	if len(matched) > 0 {
		top := matched[0]
		if n.matchMode != "all" {
			meta["matched_rule_action"] = top.Action
			mo["matched_rule_action"] = top.Action
		}
	}
	if aggs, ok := meta["window_aggregates"]; ok {
		meta["rule_window_aggregates"] = aggs
	}
	appendPath(&p, "wm/multi_rule")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/multi_rule")
	tellNextRoutes(ctx, msg, routes)
}

// tellNextRoutes 按多个关系并发分发消息。
// rulego v0.30 声明 go 1.18，其 TellNext 变参循环闭包共享 range 变量 relationType（多次关系并发触发数据竞争），
// 而多次调用 TellNext 又会在 ctx.err/ctx.out 上产生竞争。这里按目标节点走独立的 TellNode 上下文，
// 所有分支子树完成后通过清除 onEnd 的 DoOnEnd 仅通知父链完成（各叶子分支的 OnEnd 已正常触发）。
func tellNextRoutes(ctx types.RuleContext, msg types.RuleMsg, routes []string) {
	if len(routes) <= 1 {
		ctx.TellNext(msg, routes...)
		return
	}
	rc, ok := ctx.RuleChain().(*rulegoengine.RuleChainCtx)
	if !ok {
		ctx.TellNext(msg, routes[0])
		return
	}
	type branchTarget struct {
		rel   string
		node  string
		found bool
	}
	targets := make([]branchTarget, 0, len(routes))
	selfID := ctx.Self().GetNodeId()
	for _, rel := range routes {
		nodes, found := rc.GetNextNodes(selfID, rel)
		if !found || len(nodes) == 0 {
			targets = append(targets, branchTarget{rel: rel})
			continue
		}
		for _, n := range nodes {
			targets = append(targets, branchTarget{rel: rel, node: n.GetNodeId().Id, found: true})
		}
	}
	endFn := ctx.GetEndFunc()
	var wg sync.WaitGroup
	wg.Add(len(targets))
	for _, t := range targets {
		t := t
		if !t.found {
			if endFn != nil {
				endFn(ctx, msg, nil, t.rel)
			}
			wg.Done()
			continue
		}
		ctx.TellNode(ctx.GetContext(), t.node, msg, false, endFn, func() { wg.Done() })
	}
	go func() {
		wg.Wait()
		ctx.SetEndFunc(nil)
		ctx.DoOnEnd(msg, nil, "")
	}()
}

func (n *MultiRuleNode) Destroy() {}

// ===================== vLLM 模型研判 / 提示词调用 =====================

type modelCallConfig struct {
	targetKind   string
	targetID     string
	prompt       string
	timeoutSec   float64
	fallbackMode string
}

func renderPrompt(tpl string, p *FramePayload) string {
	out := tpl
	fields := map[string]any{}
	if p.Metadata != nil {
		for k, v := range p.Metadata {
			fields[k] = v
		}
		if mo, ok := p.Metadata["model_output"].(map[string]any); ok {
			for k, v := range mo {
				if _, exists := fields[k]; !exists {
					fields[k] = v
				}
				fields["model_output."+k] = v
			}
		}
	}
	for k, v := range fields {
		var s string
		switch v.(type) {
		case string, float64, bool, int, nil:
			s = toStr(v)
		default:
			b, _ := json.Marshal(v)
			s = string(b)
		}
		out = strings.ReplaceAll(out, "{{"+k+"}}", s)
		out = strings.ReplaceAll(out, "{{ "+k+" }}", s)
	}
	return out
}

// runModelCall 执行一次模型库调用，prefix 用于区分 vllm_ / prompt_ 元数据。
func runModelCall(p *FramePayload, cfg modelCallConfig, prefix, nodeLabel string) {
	meta := ensureMeta(p)
	fail := func(reason string) {
		meta[prefix+"status"] = "failed"
		meta[prefix+"called"] = false
		meta[prefix+"error"] = reason
		mo := modelOutput(p)
		mo[prefix+"status"] = "failed"
		mo[prefix+"error"] = reason
		if cfg.fallbackMode == "block" {
			blockDownstream(p)
			meta[prefix+"blocked"] = true
		}
	}
	if cfg.targetID == "" {
		meta[prefix+"status"] = "not_connected"
		fail("未选择模型库中的模型或算法，" + nodeLabel + "未接入")
		meta[prefix+"status"] = "not_connected"
		return
	}
	ep, err := resolveModelEndpoint(cfg.targetKind, cfg.targetID)
	if err != nil {
		fail("读取模型库失败：" + err.Error())
		return
	}
	meta[prefix+"model_name"] = ep.ModelName
	meta[prefix+"access_mode"] = ep.AccessMode
	if ep.Algorithm != "" {
		meta[prefix+"algorithm_name"] = ep.Algorithm
	}
	if reason := checkCallable(ep); reason != "" {
		fail(reason)
		if strings.Contains(reason, "未接入") || strings.Contains(reason, "未运行") || strings.Contains(reason, "未部署") {
			meta[prefix+"status"] = "not_connected"
		}
		return
	}
	input := map[string]any{
		"instance_id": p.InstanceID,
		"device_id":   p.DeviceID,
		"metrics":     metricItems(p),
	}
	if logs, ok := meta["logs"]; ok {
		input["logs"] = logs
	}
	if len(p.Detections) > 0 {
		input["detections"] = detectionItems(p)
	}
	if mo, ok := meta["model_output"]; ok {
		input["upstream_model_output"] = mo
	}
	if aggs, ok := meta["window_aggregates"]; ok {
		input["window_aggregates"] = aggs
	}
	ub, _ := json.Marshal(input)
	user := string(ub)
	if strings.TrimSpace(cfg.prompt) != "" {
		user = renderPrompt(cfg.prompt, p) + "\n\n上游数据：\n" + string(ub)
	}
	system := "你是运维与视觉分析助手。请只返回 JSON 对象，字段包括 need_alert、severity、confidence、root_cause、suggestion。"
	res, callErr := callChatCompletions(ep, system, user, cfg.timeoutSec)
	meta[prefix+"http_status"] = res.Status
	meta[prefix+"elapsed_ms"] = res.Elapsed.Milliseconds()
	if callErr != nil {
		fail(nodeLabel + "调用失败：" + callErr.Error())
		return
	}
	parsed := extractJSONObject(res.Content)
	if parsed == nil {
		meta[prefix+"raw_text"] = truncate(res.Content, 2000)
		if prefix == "prompt_" {
			mo := modelOutput(p)
			mo["prompt_text"] = truncate(res.Content, 4000)
			meta["prompt_text"] = truncate(res.Content, 4000)
			meta[prefix+"status"] = "success"
			meta[prefix+"called"] = true
			delete(meta, prefix+"error")
			return
		}
		fail(nodeLabel + "返回内容不是可解析的 JSON")
		return
	}
	mo := modelOutput(p)
	for k, v := range parsed {
		mo[k] = v
		meta[k] = v
	}
	mo[prefix+"output"] = parsed
	meta[prefix+"status"] = "success"
	meta[prefix+"called"] = true
	mo[prefix+"status"] = "success"
	delete(meta, prefix+"error")
	delete(mo, prefix+"error")
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

type VLLMJudgeNode struct{ cfg modelCallConfig }

func (n *VLLMJudgeNode) Type() string    { return "wm/vllm_judge" }
func (n *VLLMJudgeNode) New() types.Node { return &VLLMJudgeNode{} }
func (n *VLLMJudgeNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.cfg.targetKind = cfgString(cfg, "target_kind", "model")
	n.cfg.targetID = cfgString(cfg, "model_id", "")
	if n.cfg.targetKind == "algorithm" {
		n.cfg.targetID = cfgString(cfg, "algorithm_id", "")
	}
	n.cfg.prompt = cfgString(cfg, "prompt", "")
	n.cfg.timeoutSec = cfgFloat(cfg, "timeout_sec", 15)
	n.cfg.fallbackMode = strings.ToLower(cfgString(cfg, "fallback_mode", "pass_through"))
	return nil
}
func (n *VLLMJudgeNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	runModelCall(&p, n.cfg, "vllm_", "vLLM 模型研判")
	finishNode(ctx, msg, &p, "wm/vllm_judge")
}
func (n *VLLMJudgeNode) Destroy() {}

type PromptCallNode struct{ cfg modelCallConfig }

func (n *PromptCallNode) Type() string    { return "wm/prompt_call" }
func (n *PromptCallNode) New() types.Node { return &PromptCallNode{} }
func (n *PromptCallNode) Init(_ types.Config, c types.Configuration) error {
	cfg := cfgMap(c)
	n.cfg.targetKind = cfgString(cfg, "target_kind", "model")
	n.cfg.targetID = cfgString(cfg, "model_id", "")
	if n.cfg.targetKind == "algorithm" {
		n.cfg.targetID = cfgString(cfg, "algorithm_id", "")
	}
	n.cfg.prompt = cfgString(cfg, "prompt", "")
	n.cfg.timeoutSec = cfgFloat(cfg, "timeout_sec", 15)
	n.cfg.fallbackMode = strings.ToLower(cfgString(cfg, "fallback_mode", "pass_through"))
	return nil
}
func (n *PromptCallNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	runModelCall(&p, n.cfg, "prompt_", "模型提示词调用")
	finishNode(ctx, msg, &p, "wm/prompt_call")
}
func (n *PromptCallNode) Destroy() {}
