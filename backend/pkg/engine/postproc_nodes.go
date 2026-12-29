package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"workflow-monitor-platform/pkg/roi"
)

func init() {
	_ = rulego.Registry.Register(&ROICropNode{})
	_ = rulego.Registry.Register(&VLMVerifyNode{})
	_ = rulego.Registry.Register(&PythonPostNode{})
	_ = rulego.Registry.Register(&ConditionFilterNode{})
	_ = rulego.Registry.Register(&CountStatNode{})
}

func ensureMeta(p *FramePayload) map[string]any {
	if p.Metadata == nil {
		p.Metadata = map[string]any{}
	}
	return p.Metadata
}

// --- 1. ROICropNode (wm/roi_crop) ---

type ROICropNode struct {
	params domain.ROICropParams
}

func (n *ROICropNode) Type() string    { return "wm/roi_crop" }
func (n *ROICropNode) New() types.Node { return &ROICropNode{} }
func (n *ROICropNode) Init(_ types.Config, c types.Configuration) error {
	_ = json.Unmarshal(configToJSON(c), &n.params)
	return nil
}

func (n *ROICropNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	var cropBox *domain.BBox
	var cropPoly []domain.Point

	if p.ROIState != nil && p.ROIState.Open {
		if len(p.ROIState.Polygon) >= 3 {
			cropPoly = append([]domain.Point(nil), p.ROIState.Polygon...)
		} else if p.ROIState.Box != nil {
			b := *p.ROIState.Box
			cropBox = &b
		}
	}
	if cropBox == nil && len(cropPoly) == 0 {
		if len(n.params.Polygon) >= 3 {
			cropPoly = append([]domain.Point(nil), n.params.Polygon...)
		} else if n.params.Box != nil {
			b := *n.params.Box
			cropBox = &b
		}
	}

	if cropBox != nil {
		if n.params.Padding > 0 {
			pad := n.params.Padding
			x0 := math.Max(0, cropBox.X-pad)
			y0 := math.Max(0, cropBox.Y-pad)
			x1 := math.Min(1, cropBox.X+cropBox.Width+pad)
			y1 := math.Min(1, cropBox.Y+cropBox.Height+pad)
			cropBox = &domain.BBox{X: x0, Y: y0, Width: math.Max(0, x1-x0), Height: math.Max(0, y1-y0)}
		}
		p.CropROI = cropBox
		meta["roi_crop_applied"] = true
	} else if len(cropPoly) >= 3 {
		p.CropPolygon = cropPoly
		meta["roi_crop_applied"] = true
	} else {
		meta["roi_crop_applied"] = false
	}

	// 若上游已有检测框，则按裁剪区域过滤并保留中心点在裁剪区内的检测
	if len(p.Detections) > 0 && (cropBox != nil || len(cropPoly) >= 3) {
		kept := make([]domain.Detection, 0, len(p.Detections))
		for _, d := range p.Detections {
			if roi.Intersects(d.BBox, cropBox, cropPoly) {
				kept = append(kept, d)
			}
		}
		meta["roi_crop_filtered_out"] = len(p.Detections) - len(kept)
		p.Detections = kept
	}

	appendPath(&p, "wm/roi_crop")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/roi_crop")
	ctx.TellSuccess(msg)
}
func (n *ROICropNode) Destroy() {}

// --- 2. VLMVerifyNode (wm/vlm_verify) ---

type VLMVerifyNode struct {
	params domain.VLMVerifyParams
}

func (n *VLMVerifyNode) Type() string    { return "wm/vlm_verify" }
func (n *VLMVerifyNode) New() types.Node { return &VLMVerifyNode{} }
func (n *VLMVerifyNode) Init(_ types.Config, c types.Configuration) error {
	_ = json.Unmarshal(configToJSON(c), &n.params)
	if n.params.MaxConf <= 0 {
		n.params.MaxConf = 1.0
	}
	if n.params.TimeoutMs <= 0 {
		n.params.TimeoutMs = 3000
	}
	if n.params.FallbackPolicy == "" {
		n.params.FallbackPolicy = "pass"
	}
	return nil
}

func (n *VLMVerifyNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	if len(p.Detections) == 0 {
		appendPath(&p, "wm/vlm_verify")
		encodePayload(&msg, p)
		ctx.TellSuccess(msg)
		return
	}

	labelSet := map[string]bool{}
	for _, l := range n.params.Labels {
		if s := strings.TrimSpace(l); s != "" {
			labelSet[s] = true
		}
	}

	var candidates []domain.Detection
	var passthrough []domain.Detection
	for _, d := range p.Detections {
		inLabels := len(labelSet) == 0 || labelSet[d.Label]
		inConf := d.Confidence >= n.params.MinConf && d.Confidence <= n.params.MaxConf
		if inLabels && inConf {
			candidates = append(candidates, d)
		} else {
			passthrough = append(passthrough, d)
		}
	}

	if len(candidates) == 0 {
		appendPath(&p, "wm/vlm_verify")
		encodePayload(&msg, p)
		ctx.TellSuccess(msg)
		return
	}

	// 优先级：选择了模型库模型时走模型库（OpenAI 兼容，异步），忽略自建端点；
		// 否则填写了端点时走旧的自定义复判协议；都为空时按回退策略处理。
		if strings.TrimSpace(n.params.ModelID) != "" {
			p.Detections = n.verifyWithModel(&p, candidates, passthrough, meta)
			appendPath(&p, "wm/vlm_verify")
			encodePayload(&msg, p)
			msg.Metadata.PutValue("wm_last_node", "wm/vlm_verify")
			ctx.TellSuccess(msg)
			return
		}

		endpoint := strings.TrimSpace(n.params.Endpoint)
	if endpoint == "" {
		meta["vlm_verify_skipped"] = "no_endpoint"
		meta["vlm_fallback_policy"] = n.params.FallbackPolicy
		if n.params.FallbackPolicy == "drop" {
			p.Detections = passthrough
		}
		appendPath(&p, "wm/vlm_verify")
		encodePayload(&msg, p)
		msg.Metadata.PutValue("wm_last_node", "wm/vlm_verify")
		ctx.TellSuccess(msg)
		return
	}

	// 调用外部 VLM HTTP 复判端点
	reqBody, _ := json.Marshal(map[string]any{
		"prompt":     n.params.Prompt,
		"model_id":   n.params.ModelID,
		"frame_id":   p.FrameID,
		"detections": candidates,
	})
	httpCtx, cancel := context.WithTimeout(context.Background(), time.Duration(n.params.TimeoutMs)*time.Millisecond)
	defer cancel()
	req, reqErr := http.NewRequestWithContext(httpCtx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if reqErr != nil {
		meta["vlm_verify_error"] = reqErr.Error()
		if n.params.FallbackPolicy == "drop" {
			p.Detections = passthrough
		}
		appendPath(&p, "wm/vlm_verify")
		encodePayload(&msg, p)
		ctx.TellSuccess(msg)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, respErr := http.DefaultClient.Do(req)
	if respErr != nil || resp.StatusCode >= 400 {
		if respErr != nil {
			meta["vlm_verify_error"] = respErr.Error()
		} else {
			meta["vlm_verify_error"] = resp.Status
			_ = resp.Body.Close()
		}
		if n.params.FallbackPolicy == "drop" {
			p.Detections = passthrough
		}
		appendPath(&p, "wm/vlm_verify")
		encodePayload(&msg, p)
		ctx.TellSuccess(msg)
		return
	}
	defer resp.Body.Close()

	var vlmResp struct {
		Verified   bool     `json:"verified"`
		Reason     string   `json:"reason"`
		KeptLabels []string `json:"kept_labels"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&vlmResp); err != nil {
		meta["vlm_verify_error"] = err.Error()
		if n.params.FallbackPolicy == "drop" {
			p.Detections = passthrough
		}
	} else {
		meta["vlm_verified"] = vlmResp.Verified
		if vlmResp.Reason != "" {
			meta["vlm_reason"] = vlmResp.Reason
		}
		if !vlmResp.Verified {
			p.Detections = passthrough
		} else if len(vlmResp.KeptLabels) > 0 {
			keep := map[string]bool{}
			for _, kl := range vlmResp.KeptLabels {
				keep[kl] = true
			}
			out := append([]domain.Detection(nil), passthrough...)
			for _, d := range candidates {
				if keep[d.Label] {
					out = append(out, d)
				}
			}
			p.Detections = out
		}
	}

	appendPath(&p, "wm/vlm_verify")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/vlm_verify")
	ctx.TellSuccess(msg)
}
func (n *VLMVerifyNode) Destroy() {}

// --- 3. PythonPostNode (wm/python_post) ---

type PythonPostNode struct {
	params domain.PythonPostParams
}

func (n *PythonPostNode) Type() string    { return "wm/python_post" }
func (n *PythonPostNode) New() types.Node { return &PythonPostNode{} }
func (n *PythonPostNode) Init(_ types.Config, c types.Configuration) error {
	_ = json.Unmarshal(configToJSON(c), &n.params)
	if n.params.ExecMode == "" {
		n.params.ExecMode = "builtin_filter"
	}
	return nil
}

func (n *PythonPostNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	inCount := len(p.Detections)

	if strings.TrimSpace(n.params.Script) != "" && (n.params.ExecMode == "script" || strings.Contains(n.params.Script, "def main")) {
		n.runScript(ctx, msg, &p)
		return
	}

	excl := map[string]bool{}
	for _, l := range n.params.ExcludeLabels {
		if s := strings.TrimSpace(l); s != "" {
			excl[s] = true
		}
	}

	kept := make([]domain.Detection, 0, len(p.Detections))
	for _, d := range p.Detections {
		if excl[d.Label] {
			continue
		}
		area := d.BBox.Width * d.BBox.Height
		if n.params.MinArea > 0 && area < n.params.MinArea {
			continue
		}
		kept = append(kept, d)
	}
	if n.params.MinCount > 0 && len(kept) < n.params.MinCount {
		kept = nil
	}
	if n.params.MaxCount > 0 && len(kept) > n.params.MaxCount {
		sort.SliceStable(kept, func(i, j int) bool { return kept[i].Confidence > kept[j].Confidence })
		kept = kept[:n.params.MaxCount]
	}

	p.Detections = kept
	meta["python_post_mode"] = n.params.ExecMode
	meta["python_post_has_script"] = strings.TrimSpace(n.params.Script) != ""
	meta["python_post_input_count"] = inCount
	meta["python_post_output_count"] = len(kept)

	appendPath(&p, "wm/python_post")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/python_post")
	ctx.TellSuccess(msg)
}
func (n *PythonPostNode) Destroy() {}

// runScript 把上一模块的处理结果整体作为 inputs 传给 def main(inputs)，返回结果作为本节点输出。
func (n *PythonPostNode) runScript(ctx types.RuleContext, msg types.RuleMsg, p *FramePayload) {
	meta := ensureMeta(p)
	raw, _ := json.Marshal(p)
	var inputs map[string]any
	_ = json.Unmarshal(raw, &inputs)
	out, err := runPythonMain(n.params.Script, inputs, n.params.TimeoutMs)
	meta = ensureMeta(p)
	if err != nil {
		meta["python_exec_status"] = "failed"
		meta["python_exec_error"] = err.Error()
		meta["python_post_mode"] = "script"
		appendPath(p, "wm/python_post")
		encodePayload(&msg, *p)
		ctx.TellFailure(msg, fmt.Errorf("Python 方法执行失败：%s", err.Error()))
		return
	}
	// 出参必须保持上游结构：上游已有的顶层字段不能被悄悄丢掉。
	missing := []string{}
	for _, k := range []string{"detections", "metadata"} {
		if _, had := inputs[k]; had {
			if _, has := out[k]; !has {
				missing = append(missing, k)
			}
		}
	}
	if len(missing) > 0 {
		meta["python_exec_status"] = "failed"
		meta["python_exec_error"] = "返回结果缺少上游字段：" + strings.Join(missing, "、")
		appendPath(p, "wm/python_post")
		encodePayload(&msg, *p)
		ctx.TellFailure(msg, fmt.Errorf("Python 方法返回结构不合法，缺少上游字段：%s", strings.Join(missing, "、")))
		return
	}
	ob, _ := json.Marshal(out)
	var np FramePayload
	if derr := json.Unmarshal(ob, &np); derr != nil {
		meta["python_exec_status"] = "failed"
		meta["python_exec_error"] = "返回结果无法还原为上游结构：" + derr.Error()
		appendPath(p, "wm/python_post")
		encodePayload(&msg, *p)
		ctx.TellFailure(msg, derr)
		return
	}
	np.InstanceID = p.InstanceID
	np.ExecPath = p.ExecPath
	nm := ensureMeta(&np)
	nm["python_exec_status"] = "success"
	nm["python_post_mode"] = "script"
	delete(nm, "python_exec_error")
	appendPath(&np, "wm/python_post")
	encodePayload(&msg, np)
	msg.Metadata.PutValue("wm_last_node", "wm/python_post")
	ctx.TellSuccess(msg)
}

// --- 4. ConditionFilterNode (wm/condition_filter) ---
// 支持 filter_kind: category | duration | overlap | text

type durationState struct {
	mu      sync.Mutex
	firstMs map[string]int64
	frames  map[string]int
}

var durationRegistry sync.Map // instanceID -> *durationState

func durationFor(instanceID string) *durationState {
	if instanceID == "" {
		return &durationState{firstMs: map[string]int64{}, frames: map[string]int{}}
	}
	if v, ok := durationRegistry.Load(instanceID); ok {
		return v.(*durationState)
	}
	s := &durationState{firstMs: map[string]int64{}, frames: map[string]int{}}
	actual, _ := durationRegistry.LoadOrStore(instanceID, s)
	return actual.(*durationState)
}

type ConditionFilterNode struct {
	params domain.ConditionFilterParams
	re     *regexp.Regexp
}

func (n *ConditionFilterNode) Type() string    { return "wm/condition_filter" }
func (n *ConditionFilterNode) New() types.Node { return &ConditionFilterNode{} }
func (n *ConditionFilterNode) Init(_ types.Config, c types.Configuration) error {
	_ = json.Unmarshal(configToJSON(c), &n.params)
	if n.params.FilterKind == "" {
		n.params.FilterKind = "category"
	}
	if strings.TrimSpace(n.params.Pattern) != "" {
		if compiled, err := regexp.Compile(n.params.Pattern); err == nil {
			n.re = compiled
		}
	}
	return nil
}

func bboxIoU(a, b domain.BBox) float64 {
	x1 := math.Max(a.X, b.X)
	y1 := math.Max(a.Y, b.Y)
	x2 := math.Min(a.X+a.Width, b.X+b.Width)
	y2 := math.Min(a.Y+a.Height, b.Y+b.Height)
	inter := math.Max(0, x2-x1) * math.Max(0, y2-y1)
	if inter <= 0 {
		return 0
	}
	union := a.Width*a.Height + b.Width*b.Height - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}

func (n *ConditionFilterNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	kind := n.params.FilterKind
	meta["condition_filter_kind"] = kind

	switch kind {
	case "category":
		allow := map[string]bool{}
		for _, l := range n.params.AllowLabels {
			if s := strings.TrimSpace(l); s != "" {
				allow[s] = true
			}
		}
		excl := map[string]bool{}
		for _, l := range n.params.ExcludeLabels {
			if s := strings.TrimSpace(l); s != "" {
				excl[s] = true
			}
		}
		kept := make([]domain.Detection, 0, len(p.Detections))
		for _, d := range p.Detections {
			if len(allow) > 0 && !allow[d.Label] {
				continue
			}
			if excl[d.Label] {
				continue
			}
			if n.params.MinConf > 0 && d.Confidence < n.params.MinConf {
				continue
			}
			kept = append(kept, d)
		}
		p.Detections = kept

	case "duration":
		st := durationFor(p.InstanceID)
		nowMs := p.TimestampMs
		if nowMs == 0 {
			nowMs = time.Now().UnixMilli()
		}
		st.mu.Lock()
		seenNow := map[string]bool{}
		for _, d := range p.Detections {
			seenNow[d.Label] = true
			if _, ok := st.firstMs[d.Label]; !ok {
				st.firstMs[d.Label] = nowMs
			}
			st.frames[d.Label]++
		}
		for lbl := range st.firstMs {
			if !seenNow[lbl] {
				delete(st.firstMs, lbl)
				delete(st.frames, lbl)
			}
		}
		kept := make([]domain.Detection, 0, len(p.Detections))
		for _, d := range p.Detections {
			durSec := float64(nowMs-st.firstMs[d.Label]) / 1000.0
			frames := st.frames[d.Label]
			okDur := n.params.MinDurationSec <= 0 || durSec >= n.params.MinDurationSec
			okFrm := n.params.MinFrames <= 0 || frames >= n.params.MinFrames
			if okDur && okFrm {
				kept = append(kept, d)
			}
		}
		st.mu.Unlock()
		p.Detections = kept

	case "overlap":
		minIoU := n.params.MinIoU
		if minIoU <= 0 {
			minIoU = 0.1
		}
		maxIoU := n.params.MaxIoU
		la := strings.TrimSpace(n.params.LabelA)
		lb := strings.TrimSpace(n.params.LabelB)
		matchedIdx := map[int]bool{}
		for i := 0; i < len(p.Detections); i++ {
			for j := i + 1; j < len(p.Detections); j++ {
				di, dj := p.Detections[i], p.Detections[j]
				pairOK := true
				if la != "" && lb != "" {
					pairOK = (di.Label == la && dj.Label == lb) || (di.Label == lb && dj.Label == la)
				} else if la != "" {
					pairOK = di.Label == la || dj.Label == la
				}
				if !pairOK {
					continue
				}
				iou := bboxIoU(di.BBox, dj.BBox)
				if iou >= minIoU && (maxIoU <= 0 || iou <= maxIoU) {
					matchedIdx[i] = true
					matchedIdx[j] = true
				}
			}
		}
		kept := make([]domain.Detection, 0, len(matchedIdx))
		for i, d := range p.Detections {
			if matchedIdx[i] {
				kept = append(kept, d)
			}
		}
		p.Detections = kept

	case "text":
		if n.re != nil {
			kept := make([]domain.Detection, 0, len(p.Detections))
			for _, d := range p.Detections {
				matched := n.re.MatchString(d.Label)
				if n.params.Negate {
					matched = !matched
				}
				if matched {
					kept = append(kept, d)
				}
			}
			p.Detections = kept
		}

	case "ppe_wear":
		p.Detections = filterPPEWear(p.Detections, n.params)
		meta["ppe_wear_count"] = len(p.Detections)
		meta["ppe_match_basis"] = "人员框相对区域（无姿态/头部模型时用人框上部或躯干带近似）"

	case "proximity":
		p.Detections = filterProximity(p.Detections, n.params)
		meta["proximity_count"] = len(p.Detections)
		mode := strings.TrimSpace(n.params.DistanceMode)
		if mode == "" {
			mode = "bbox_gap"
		}
		meta["proximity_distance_mode"] = mode
	}

	appendPath(&p, "wm/condition_filter")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/condition_filter")
	ctx.TellSuccess(msg)
}
func (n *ConditionFilterNode) Destroy() {}

// --- 5. CountStatNode (wm/count_stat) ---

type CountStatNode struct {
	params domain.CountStatParams
}

func (n *CountStatNode) Type() string    { return "wm/count_stat" }
func (n *CountStatNode) New() types.Node { return &CountStatNode{} }
func (n *CountStatNode) Init(_ types.Config, c types.Configuration) error {
	_ = json.Unmarshal(configToJSON(c), &n.params)
	if n.params.Mode == "" {
		n.params.Mode = "ge"
	}
	return nil
}

func (n *CountStatNode) OnMsg(ctx types.RuleContext, msg types.RuleMsg) {
	p, err := decodePayload(msg)
	if err != nil {
		ctx.TellFailure(msg, err)
		return
	}
	meta := ensureMeta(&p)
	filter := map[string]bool{}
	for _, l := range n.params.Labels {
		if s := strings.TrimSpace(l); s != "" {
			filter[s] = true
		}
	}
	byLabel := map[string]int{}
	matched := make([]domain.Detection, 0, len(p.Detections))
	for _, d := range p.Detections {
		if len(filter) > 0 && !filter[d.Label] {
			continue
		}
		byLabel[d.Label]++
		matched = append(matched, d)
	}
	total := len(matched)
	triggered := true
	switch n.params.Mode {
	case "le":
		if n.params.MaxCount > 0 {
			triggered = total <= n.params.MaxCount
		}
	case "range":
		if n.params.MinCount > 0 && total < n.params.MinCount {
			triggered = false
		}
		if n.params.MaxCount > 0 && total > n.params.MaxCount {
			triggered = false
		}
	default: // "ge"
		if n.params.MinCount > 0 {
			triggered = total >= n.params.MinCount
		}
	}
	meta["count_stat_total"] = total
	meta["count_stat_by_label"] = byLabel
	meta["count_stat_triggered"] = triggered
	if !triggered {
		p.Detections = nil
	} else if len(filter) > 0 {
		p.Detections = matched
	}

	appendPath(&p, "wm/count_stat")
	encodePayload(&msg, p)
	msg.Metadata.PutValue("wm_last_node", "wm/count_stat")
	ctx.TellSuccess(msg)
}
func (n *CountStatNode) Destroy() {}
