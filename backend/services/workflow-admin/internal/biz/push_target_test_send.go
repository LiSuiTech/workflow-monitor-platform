package biz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
)

const (
	pushTestTimeout      = 5 * time.Second
	pushTestPreviewLimit = 2048
	defaultPushTestMsg   = "Workflow 监控平台测试推送"
)

type PushTestResult struct {
	OK              bool            `json:"ok"`
	StatusCode      int             `json:"status_code"`
	LatencyMS       float64         `json:"latency_ms"`
	URL             string          `json:"url"`
	SentPayload     PushTestPayload `json:"sent_payload"`
	ResponsePreview string          `json:"response_preview"`
	Error           string          `json:"error"`
}

// TestPushTarget 向已保存的推送地址发送一条带测试标记的示例告警，不写入告警记录。
func (uc *AdminUsecase) TestPushTarget(ctx context.Context, id, message string) (*PushTestResult, error) {
	target, err := uc.store.GetPushTarget(ctx, id)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, fmt.Errorf("push target %s not found", id)
	}
	return sendPushTest(ctx, target, message), nil
}

func sendPushTest(ctx context.Context, target *domain.PushTarget, message string) *PushTestResult {
	if strings.TrimSpace(message) == "" {
		message = defaultPushTestMsg
	}
	now := time.Now().UTC()
	eventID := "test-" + uuid.NewString()
	bbox := domain.BBox{X: 100, Y: 120, Width: 80, Height: 160}
	detection := domain.Detection{Label: "person", Confidence: 0.95, BBox: bbox, TrackID: "test-track-1"}
	payload := PushTestPayload{
		"event_id":      eventID,
		"test":          true,
		"target_id":     target.ID,
		"target_name":   target.Name,
		"instance_id":   "test-instance",
		"workflow_name": "测试流程",
		"device_name":   "测试设备",
		"labels":        []string{"person"},
		"detections":    []domain.Detection{detection},
		"occurred_at":   now.Format(time.RFC3339),
		"message":       message,
		// 与运行时数据推送节点的实际 payload 保持一致，便于接收方复用解析逻辑。
		"alarm": domain.AlarmEvent{
			ID:         eventID,
			InstanceID: "test-instance",
			WorkflowID: "test-workflow",
			DeviceID:   "test-device",
			Label:      "person",
			TrackID:    "test-track-1",
			Confidence: 0.95,
			BBox:       bbox,
			Evidence:   map[string]any{"test": true, "detections": []domain.Detection{detection}},
			CreatedAt:  now,
		},
		"content":          "image",
		"image_source":     "annotated",
		"video_before_sec": 0,
		"video_after_sec":  0,
		"extra_fields":     map[string]any{},
	}
	result := &PushTestResult{URL: target.Address, SentPayload: payload}
	start := time.Now()
	defer func() { result.LatencyMS = math.Round(float64(time.Since(start))/float64(time.Millisecond)*100) / 100 }()

	parsed, err := url.Parse(strings.TrimSpace(target.Address))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		result.Error = "推送地址无效，请填写完整的 http:// 或 https:// 地址"
		return result
	}
	body, err := json.Marshal(payload)
	if err != nil {
		result.Error = "生成测试数据失败：" + err.Error()
		return result
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsed.String(), bytes.NewReader(body))
	if err != nil {
		result.Error = "创建测试请求失败：" + err.Error()
		return result
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", eventID)
	req.Header.Set("User-Agent", "workflow-monitor-dispatcher/1")

	client := &http.Client{
		Timeout: pushTestTimeout,
		// 直接报告目标地址本身的响应，避免重定向把 POST 变成 GET。
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		result.Error = describePushTestError(err, parsed)
		return result
	}
	defer resp.Body.Close()
	result.StatusCode = resp.StatusCode
	preview, readErr := io.ReadAll(io.LimitReader(resp.Body, pushTestPreviewLimit))
	result.ResponsePreview = pushTestPreview(preview)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		result.Error = fmt.Sprintf("目标地址返回 HTTP %d", resp.StatusCode)
		if text := http.StatusText(resp.StatusCode); text != "" {
			result.Error += " " + text
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			if loc := resp.Header.Get("Location"); loc != "" {
				result.Error += "（重定向至 " + loc + "，请直接配置最终接收地址）"
			}
		}
		return result
	}
	if readErr != nil {
		result.Error = "目标地址已返回响应，但读取响应内容失败：" + describePushTestError(readErr, parsed)
		return result
	}
	result.OK = true
	return result
}

func pushTestPreview(b []byte) string {
	if len(b) > pushTestPreviewLimit {
		b = b[:pushTestPreviewLimit]
	}
	if len(b) == pushTestPreviewLimit {
		// 去掉截断产生的不完整 UTF-8 字符。
		for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
			if utf8.RuneStart(b[i]) {
				if !utf8.FullRune(b[i:]) {
					b = b[:i]
				}
				break
			}
		}
	}
	return string(b)
}

func describePushTestError(err error, target *url.URL) string {
	var netErr net.Error
	var dnsErr *net.DNSError
	detail := err.Error()
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		detail = urlErr.Err.Error()
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		return "推送超时：目标地址未在 5 秒内完成响应（" + detail + "）"
	case errors.Is(err, context.Canceled):
		return "测试推送已取消"
	case errors.As(err, &dnsErr):
		return "域名解析失败：无法解析 " + target.Hostname() + "（" + detail + "）"
	case errors.Is(err, syscall.ECONNREFUSED):
		msg := "连接被拒绝：目标地址未启动服务或端口未开放（" + detail + "）"
		host := target.Hostname()
		if host == "localhost" || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()) {
			msg += "。请注意：平台在容器中运行时，localhost/127.0.0.1 指向容器自身"
		}
		return msg
	default:
		return "连接目标地址失败：" + detail
	}
}

// PushTestPayload 固定测试数据的字段顺序，便于在界面中查看主要信息。
type PushTestPayload map[string]any

func (p PushTestPayload) MarshalJSON() ([]byte, error) {
	order := []string{"event_id", "test", "target_id", "target_name", "instance_id", "workflow_name", "device_name", "labels", "detections", "occurred_at", "message", "alarm", "content", "image_source", "video_before_sec", "video_after_sec", "extra_fields"}
	var b bytes.Buffer
	b.WriteByte('{')
	seen := map[string]bool{}
	write := func(k string) error {
		v, ok := p[k]
		if !ok || seen[k] {
			return nil
		}
		if len(seen) > 0 {
			b.WriteByte(',')
		}
		seen[k] = true
		key, _ := json.Marshal(k)
		value, err := json.Marshal(v)
		if err != nil {
			return err
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(value)
		return nil
	}
	for _, k := range order {
		if err := write(k); err != nil {
			return nil, err
		}
	}
	var rest []string
	for k := range p {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		if err := write(k); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}
