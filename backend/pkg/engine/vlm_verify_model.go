package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/evidence"
)

// VLM 复判（模型库 / OpenAI 兼容）采用异步方式：规则链本身不等待模型返回，
// 结果按目标缓存，后续帧复用。未返回结果的目标保留在检测结果中（预览照常画框），
// 但通过 Evidence["vlm_pending"] 标记，告警计算时排除。

const (
	vlmEvidencePending = "vlm_pending"
	vlmEvidenceStatus  = "vlm_status"
	vlmReuseTTL        = 10 * time.Second
	vlmMinInterval     = 2 * time.Second
	vlmMaxConcurrent   = 2
)

type vlmFrameImage struct {
	rgb    []byte
	w, h   int
	jpeg   []byte
	stored time.Time
}

var (
	vlmFrameMu sync.Mutex
	vlmFrames  = map[string]*vlmFrameImage{}
)

func vlmFrameKey(instanceID, deviceID string) string { return instanceID + "|" + deviceID }

// SetVLMFrameImage 由运行时在处理一帧前登记该帧画面，供 VLM 复判节点取图。
func SetVLMFrameImage(instanceID, deviceID string, rgb []byte, width, height int) {
	if len(rgb) == 0 || width <= 0 || height <= 0 || len(rgb) != width*height*3 {
		return
	}
	vlmFrameMu.Lock()
	defer vlmFrameMu.Unlock()
	vlmFrames[vlmFrameKey(instanceID, deviceID)] = &vlmFrameImage{rgb: rgb, w: width, h: height, stored: time.Now()}
	if len(vlmFrames) > 256 {
		for k, v := range vlmFrames {
			if time.Since(v.stored) > time.Minute {
				delete(vlmFrames, k)
			}
		}
	}
}

// ClearVLMInstanceState 清理实例的复判缓存。
func ClearVLMInstanceState(instanceID string) {
	vlmFrameMu.Lock()
	for k := range vlmFrames {
		if strings.HasPrefix(k, instanceID+"|") {
			delete(vlmFrames, k)
		}
	}
	vlmFrameMu.Unlock()
	vlmState.mu.Lock()
	for k := range vlmState.entries {
		if strings.HasPrefix(k, instanceID+"|") {
			delete(vlmState.entries, k)
		}
	}
	for k := range vlmState.lastCall {
		if strings.HasPrefix(k, instanceID+"|") {
			delete(vlmState.lastCall, k)
		}
	}
	delete(vlmState.lastStatus, instanceID)
	vlmState.mu.Unlock()
}

func vlmFrameJPEG(instanceID, deviceID string) ([]byte, bool) {
	vlmFrameMu.Lock()
	img := vlmFrames[vlmFrameKey(instanceID, deviceID)]
	if img == nil {
		vlmFrameMu.Unlock()
		return nil, false
	}
	if img.jpeg != nil {
		j := img.jpeg
		vlmFrameMu.Unlock()
		return j, true
	}
	rgb, w, h := img.rgb, img.w, img.h
	vlmFrameMu.Unlock()
	j, err := evidence.EncodeJPEG(rgb, w, h, 80)
	if err != nil {
		return nil, false
	}
	vlmFrameMu.Lock()
	if cur := vlmFrames[vlmFrameKey(instanceID, deviceID)]; cur == img {
		img.jpeg = j
	}
	vlmFrameMu.Unlock()
	return j, true
}

type vlmEntry struct {
	pending  bool
	verified bool
	failed   bool
	reason   string
	updated  time.Time
}

type vlmStatus struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Model   string `json:"model,omitempty"`
	At      string `json:"at"`
}

var vlmState = struct {
	mu         sync.Mutex
	entries    map[string]*vlmEntry
	lastCall   map[string]time.Time
	lastStatus map[string]vlmStatus
	inflight   int
}{entries: map[string]*vlmEntry{}, lastCall: map[string]time.Time{}, lastStatus: map[string]vlmStatus{}}

// VLMLastStatus 返回实例最近一次复判状态（供接口/排查使用）。
func VLMLastStatus(instanceID string) (map[string]any, bool) {
	vlmState.mu.Lock()
	defer vlmState.mu.Unlock()
	s, ok := vlmState.lastStatus[instanceID]
	if !ok {
		return nil, false
	}
	return map[string]any{"state": s.State, "message": s.Message, "model": s.Model, "at": s.At}, true
}

func vlmSetStatus(instanceID, state, msg, model string) {
	vlmState.mu.Lock()
	vlmState.lastStatus[instanceID] = vlmStatus{State: state, Message: msg, Model: model, At: time.Now().UTC().Format(time.RFC3339)}
	vlmState.mu.Unlock()
}

func vlmTargetKey(p *FramePayload, d domain.Detection) string {
	if d.TrackID != "" {
		return p.InstanceID + "|" + p.DeviceID + "|" + d.Label + "|t:" + d.TrackID
	}
	q := func(v float64) int { return int(v*12 + 0.5) }
	return fmt.Sprintf("%s|%s|%s|b:%d,%d,%d,%d", p.InstanceID, p.DeviceID, d.Label, q(d.BBox.X), q(d.BBox.Y), q(d.BBox.Width), q(d.BBox.Height))
}

func markVLMPending(d domain.Detection, status string) domain.Detection {
	ev := map[string]any{}
	for k, v := range d.Evidence {
		ev[k] = v
	}
	ev[vlmEvidencePending] = true
	ev[vlmEvidenceStatus] = status
	d.Evidence = ev
	return d
}

func clearVLMMark(d domain.Detection) domain.Detection {
	if d.Evidence == nil {
		return d
	}
	if _, ok := d.Evidence[vlmEvidencePending]; !ok {
		return d
	}
	ev := map[string]any{}
	for k, v := range d.Evidence {
		if k != vlmEvidencePending && k != vlmEvidenceStatus {
			ev[k] = v
		}
	}
	d.Evidence = ev
	return d
}

// FilterVLMPendingForAlarm 去掉尚未复判（或复判中）的目标，这些目标不能触发告警。
func FilterVLMPendingForAlarm(dets []domain.Detection) []domain.Detection {
	out := make([]domain.Detection, 0, len(dets))
	for _, d := range dets {
		if d.Evidence != nil {
			if v, ok := d.Evidence[vlmEvidencePending].(bool); ok && v {
				continue
			}
		}
		out = append(out, d)
	}
	return out
}

type vlmVerdict struct {
	Verified   *bool    `json:"verified"`
	Reason     string   `json:"reason"`
	KeptLabels []string `json:"kept_labels"`
	Results    []struct {
		Index    int    `json:"index"`
		Verified *bool  `json:"verified"`
		Reason   string `json:"reason"`
	} `json:"results"`
}

func extractVLMJSONObject(s string) string {
	s = strings.TrimSpace(s)
	i := strings.Index(s, "{")
	j := strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return ""
	}
	return s[i : j+1]
}

func isDeepSeekEndpoint(base string) bool {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "deepseek.com" || strings.HasSuffix(h, ".deepseek.com")
}

// callVLMModel 调用 OpenAI 兼容 /v1/chat/completions，附带当前画面的 JPEG base64。
func callVLMModel(ep *ModelEndpoint, prompt string, jpeg []byte, candidates []domain.Detection, timeout time.Duration) (vlmVerdict, error) {
	var verdict vlmVerdict
	reqURL := chatCompletionsURL(ep.Endpoint)
	if reqURL == "" {
		return verdict, fmt.Errorf("模型「%s」未配置服务地址", ep.ModelName)
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	type cand struct {
		Index      int     `json:"index"`
		Label      string  `json:"label"`
		Confidence float64 `json:"confidence"`
		BBox       any     `json:"bbox"`
	}
	list := make([]cand, 0, len(candidates))
	for i, d := range candidates {
		list = append(list, cand{Index: i, Label: d.Label, Confidence: d.Confidence, BBox: d.BBox})
	}
	candJSON, _ := json.Marshal(list)
	if strings.TrimSpace(prompt) == "" {
		prompt = "请判断画面中是否真实存在告警目标，排除反光、阴影等误报"
	}
	userText := prompt + "\n候选目标（bbox 为相对画面宽高的归一化坐标 x,y,width,height）：" + string(candJSON) +
		"\n请只输出一个 JSON 对象，不要输出其他文字：" + `{"results":[{"index":0,"verified":true,"reason":"简短理由"}]}` + "，" +
		"results 必须包含每个候选目标的 index；verified=true 表示目标真实存在，false 表示误报。"
	body := map[string]any{
		"model": ep.ServedModel,
		"messages": []map[string]any{
			{"role": "system", "content": "你是视频监控告警复判助手，只输出 JSON。"},
			{"role": "user", "content": []map[string]any{
				{"type": "text", "text": userText},
				{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpeg)}},
			}},
		},
		"temperature": 0,
	}
	if isDeepSeekEndpoint(ep.Endpoint) {
		// DeepSeek 默认开启思考模式；复判只需结构化结论，关闭以降低时延和费用。
		body["thinking"] = map[string]any{"type": "disabled"}
	}
	raw, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(raw))
	if err != nil {
		return verdict, err
	}
	req.Header.Set("Content-Type", "application/json")
	if ep.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return verdict, fmt.Errorf("请求超时（%d 毫秒）", timeout.Milliseconds())
		}
		return verdict, fmt.Errorf("请求失败：%s", sanitizeErr(err))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return verdict, fmt.Errorf("模型服务返回 HTTP %d", resp.StatusCode)
	}
	var envelope struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil || len(envelope.Choices) == 0 {
		return verdict, fmt.Errorf("模型响应不是 OpenAI 格式")
	}
	obj := extractVLMJSONObject(envelope.Choices[0].Message.Content)
	if obj == "" {
		return verdict, fmt.Errorf("模型回复中没有 JSON 判定")
	}
	if err := json.Unmarshal([]byte(obj), &verdict); err != nil {
		return verdict, fmt.Errorf("模型回复 JSON 解析失败")
	}
	if verdict.Verified == nil && len(verdict.Results) == 0 && len(verdict.KeptLabels) == 0 {
		return verdict, fmt.Errorf("模型回复缺少 verified 判定")
	}
	return verdict, nil
}

// verifyWithModel 处理选择了模型库模型的复判。返回更新后的检测列表。
func (n *VLMVerifyNode) verifyWithModel(p *FramePayload, candidates, passthrough []domain.Detection, meta map[string]any) []domain.Detection {
	modelID := strings.TrimSpace(n.params.ModelID)
	drop := n.params.FallbackPolicy == "drop"
	fail := func(reason string) []domain.Detection {
		meta["vlm_verify_error"] = reason
		meta["vlm_fallback_policy"] = n.params.FallbackPolicy
		vlmSetStatus(p.InstanceID, "error", reason, modelID)
		log.Printf("vlm_verify instance=%s model=%s: %s (fallback=%s)", p.InstanceID, modelID, reason, n.params.FallbackPolicy)
		if drop {
			return passthrough
		}
		out := append([]domain.Detection(nil), passthrough...)
		for _, d := range candidates {
			out = append(out, clearVLMMark(d))
		}
		return out
	}

	// 监控范围（ROI / 监控范围）关闭时不调用模型，也不产生告警。
	if !(p.ROIOpen || p.ScopeOpen) {
		meta["vlm_verify_skipped"] = "scope_closed"
		out := append([]domain.Detection(nil), passthrough...)
		for _, d := range candidates {
			out = append(out, clearVLMMark(d))
		}
		return out
	}

	ep, err := resolveModelEndpoint("model", modelID)
	if err != nil {
		return fail(err.Error())
	}
	if reason := checkCallable(ep); reason != "" {
		return fail(reason)
	}

	timeout := time.Duration(n.params.TimeoutMs) * time.Millisecond
	if n.params.TimeoutMs <= 3000 {
		// 旧默认 3000 毫秒对视觉大模型偏短，选了模型时按 15 秒处理。
		timeout = 15 * time.Second
	}

	now := time.Now()
	out := append([]domain.Detection(nil), passthrough...)
	var need []domain.Detection
	var needKeys []string
	pendingCount, rejected := 0, 0
	vlmState.mu.Lock()
	for _, d := range candidates {
		key := vlmTargetKey(p, d)
		e := vlmState.entries[key]
		if e != nil && !e.pending && now.Sub(e.updated) <= vlmReuseTTL {
			switch {
			case e.failed:
				if drop {
					rejected++
					continue
				}
				out = append(out, clearVLMMark(d))
			case e.verified:
				out = append(out, clearVLMMark(d))
			default:
				rejected++
			}
			continue
		}
		if e == nil || !e.pending {
			need = append(need, d)
			needKeys = append(needKeys, key)
		}
		pendingCount++
		out = append(out, markVLMPending(d, "pending"))
	}
	callKey := p.InstanceID + "|" + p.DeviceID
	start := false
	if len(need) > 0 && vlmState.inflight < vlmMaxConcurrent && now.Sub(vlmState.lastCall[callKey]) >= vlmMinInterval {
		start = true
		vlmState.inflight++
		vlmState.lastCall[callKey] = now
		for _, k := range needKeys {
			vlmState.entries[k] = &vlmEntry{pending: true, updated: now}
		}
	}
	// 顺带清理过期条目
	for k, e := range vlmState.entries {
		if !e.pending && now.Sub(e.updated) > 5*vlmReuseTTL {
			delete(vlmState.entries, k)
		}
	}
	vlmState.mu.Unlock()

	if start {
		jpeg, ok := vlmFrameJPEG(p.InstanceID, p.DeviceID)
		if !ok {
			vlmState.mu.Lock()
			vlmState.inflight--
			for _, k := range needKeys {
				vlmState.entries[k] = &vlmEntry{failed: true, reason: "当前画面不可用", updated: time.Now()}
			}
			vlmState.mu.Unlock()
			return fail("当前画面不可用，无法复判")
		}
		instID := p.InstanceID
		go func(keys []string, cands []domain.Detection, jpeg []byte) {
			verdict, callErr := callVLMModel(ep, n.params.Prompt, jpeg, cands, timeout)
			vlmState.mu.Lock()
			vlmState.inflight--
			done := time.Now()
			if callErr != nil {
				for _, k := range keys {
					vlmState.entries[k] = &vlmEntry{failed: true, reason: callErr.Error(), updated: done}
				}
			} else {
				for i, k := range keys {
					verified := true
					reason := verdict.Reason
					if len(verdict.Results) > 0 {
						found := false
						for _, r := range verdict.Results {
							if r.Index == i && r.Verified != nil {
								verified = *r.Verified
								found = true
								if r.Reason != "" {
									reason = r.Reason
								}
							}
						}
						if !found {
							vlmState.entries[k] = &vlmEntry{failed: true, reason: "模型回复缺少该目标的判定", updated: done}
							continue
						}
					} else if verdict.Verified != nil {
						verified = *verdict.Verified
					}
					if verified && len(verdict.KeptLabels) > 0 {
						verified = false
						for _, kl := range verdict.KeptLabels {
							if kl == cands[i].Label {
								verified = true
							}
						}
					}
					vlmState.entries[k] = &vlmEntry{verified: verified, reason: reason, updated: done}
				}
			}
			vlmState.mu.Unlock()
			if callErr != nil {
				vlmSetStatus(instID, "error", callErr.Error(), ep.ModelName)
				log.Printf("vlm_verify instance=%s model=%s: %s (fallback=%s)", instID, ep.ModelName, callErr.Error(), n.params.FallbackPolicy)
			} else {
				vlmSetStatus(instID, "ok", "", ep.ModelName)
			}
		}(needKeys, need, jpeg)
	}

	meta["vlm_verify_mode"] = "model_async"
	if pendingCount > 0 {
		meta["vlm_verify_pending"] = pendingCount
	}
	if rejected > 0 {
		meta["vlm_verify_rejected"] = rejected
	}
	if st, ok := VLMLastStatus(p.InstanceID); ok {
		meta["vlm_verify_last_status"] = st
		if st["state"] == "error" {
			meta["vlm_verify_error"] = st["message"]
		}
	}
	return out
}
