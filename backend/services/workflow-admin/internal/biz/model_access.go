package biz

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

type deployStatusSetter interface {
	SetModelDeployStatus(ctx context.Context, id, status, errMsg string) error
}

func (uc *AdminUsecase) setDeployStatus(ctx context.Context, id, status, errMsg string) {
	if s, ok := uc.store.(deployStatusSetter); ok {
		_ = s.SetModelDeployStatus(ctx, id, status, errMsg)
	}
}

// ModelTestResult 测试请求结果（不含密钥）。
type ModelTestResult struct {
	OK         bool   `json:"ok"`
	Status     string `json:"status"`
	HTTPStatus int    `json:"http_status"`
	ElapsedMs  int64  `json:"elapsed_ms"`
	Endpoint   string `json:"endpoint"`
	Error      string `json:"error,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

func normalizeAccess(m *domain.Model) {
	if m.AccessMode != "api" {
		m.AccessMode = "local"
	}
	if m.AccessMode == "api" && m.APIProtocol == "" {
		m.APIProtocol = "openai"
	}
}

// RedactModel 返回副本并去掉密钥。
func RedactModel(m domain.Model) domain.Model {
	normalizeAccess(&m)
	m.APIKeySet = m.APIKey != "" || m.APIKeySet
	m.APIKey = ""
	return m
}

func hostPortOf(endpoint string) string {
	e := strings.TrimSpace(endpoint)
	if e == "" {
		return ""
	}
	if strings.Contains(e, "://") {
		if u, err := url.Parse(e); err == nil {
			if u.Port() != "" {
				return u.Host
			}
			if u.Scheme == "https" {
				return u.Hostname() + ":443"
			}
			return u.Hostname() + ":80"
		}
	}
	return e
}

func tcpProbe(endpoint string) error {
	hp := hostPortOf(endpoint)
	if hp == "" {
		return fmt.Errorf("未配置本地服务地址")
	}
	c, err := net.DialTimeout("tcp", hp, 3*time.Second)
	if err != nil {
		return err
	}
	return c.Close()
}

func isYOLO(m *domain.Model) bool {
	s := strings.ToLower(m.Name + " " + m.URI)
	return strings.Contains(s, "yolo")
}

func defaultLocalEndpoint(m *domain.Model) (string, string) {
	if m.LocalEndpoint != "" {
		proto := m.LocalProtocol
		if proto == "" {
			if strings.HasPrefix(m.LocalEndpoint, "http") {
				proto = "openai"
			} else {
				proto = "grpc"
			}
		}
		return m.LocalEndpoint, proto
	}
	if isYOLO(m) {
		return "host.docker.internal:50051", "grpc"
	}
	return "", ""
}

func chatURL(base string) string {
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

func modelsURL(base string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(b, "/chat/completions") {
		b = strings.TrimSuffix(b, "/chat/completions")
	}
	if strings.HasSuffix(b, "/v1") {
		return b + "/models"
	}
	return b + "/v1/models"
}

// probeAPI 通过 GET /v1/models 测试 OpenAI 兼容服务连通性。
func probeAPI(base, key string) ModelTestResult {
	res := ModelTestResult{Endpoint: modelsURL(base)}
	if strings.TrimSpace(base) == "" {
		res.Status = "not_connected"
		res.Error = "未配置 API 地址，未接入"
		return res
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, res.Endpoint, nil)
	if err != nil {
		res.Status = "failed"
		res.Error = err.Error()
		return res
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	res.ElapsedMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Status = "failed"
		res.Error = "连接失败：" + stripURLErr(err)
		return res
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	res.HTTPStatus = resp.StatusCode
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		res.OK = true
		res.Status = "connected"
		res.Detail = summarizeModels(body)
		return res
	}
	res.Status = "failed"
	res.Error = fmt.Sprintf("服务返回 HTTP %d", resp.StatusCode)
	return res
}

func summarizeModels(body []byte) string {
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &parsed) == nil && len(parsed.Data) > 0 {
		ids := []string{}
		for i, d := range parsed.Data {
			if i >= 5 {
				break
			}
			ids = append(ids, d.ID)
		}
		return "可用模型：" + strings.Join(ids, "、")
	}
	return ""
}

func stripURLErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		return s[i+2:]
	}
	return s
}

// RefreshModelStatus 计算并保存模型当前部署 / 连接状态。
func (uc *AdminUsecase) RefreshModelStatus(ctx context.Context, m *domain.Model) {
	normalizeAccess(m)
	if m.AccessMode == "api" {
		if strings.TrimSpace(m.APIBaseURL) == "" {
			m.DeployStatus, m.DeployError = "not_connected", "未配置 API 地址，未接入"
		} else if m.DeployStatus == "" {
			m.DeployStatus = "untested"
		}
		return
	}
	ep, proto := defaultLocalEndpoint(m)
	if ep == "" {
		if m.DeployStatus == "" || m.DeployStatus == "running" {
			m.DeployStatus = "not_deployed"
		}
		return
	}
	if err := tcpProbe(ep); err != nil {
		m.DeployStatus = "stopped"
		m.DeployError = "本地服务 " + ep + " 不可达"
		return
	}
	_ = proto
	m.DeployStatus = "running"
	m.DeployError = ""
	if m.LocalEndpoint == "" {
		m.LocalEndpoint = ep
	}
}

func (uc *AdminUsecase) ListModelsWithStatus(ctx context.Context) ([]domain.Model, error) {
	items, err := uc.store.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Model, 0, len(items))
	for _, m := range items {
		uc.RefreshModelStatus(ctx, &m)
		out = append(out, RedactModel(m))
	}
	return out, nil
}

// DeployModel 本地部署：登记部署并探测本地服务。已有 YOLO11n 本地服务只做关联探测，不重新拉起。
func (uc *AdminUsecase) DeployModel(ctx context.Context, id string) (*domain.Model, error) {
	m, err := uc.store.GetModel(ctx, id)
	if err != nil {
		return nil, err
	}
	normalizeAccess(m)
	if m.AccessMode != "local" {
		return nil, fmt.Errorf("API 请求方式的模型不需要本地部署，请使用测试请求")
	}
	ep, proto := defaultLocalEndpoint(m)
	status, errMsg := "not_deployed", ""
	switch {
	case ep == "":
		errMsg = "未配置本地服务地址，且平台没有可用于该模型的本地部署器"
	case tcpProbe(ep) != nil:
		status, errMsg = "failed", "本地服务 "+ep+" 不可达，部署未生效"
	default:
		status = "running"
	}
	if m.LocalEndpoint == "" && ep != "" {
		m.LocalEndpoint = ep
		m.LocalProtocol = proto
		_ = uc.store.SaveModel(ctx, m)
	}
	uc.setDeployStatus(ctx, id, status, errMsg)
	m.DeployStatus, m.DeployError = status, errMsg
	r := RedactModel(*m)
	return &r, nil
}

func (uc *AdminUsecase) StartModel(ctx context.Context, id string) (*domain.Model, error) {
	return uc.DeployModel(ctx, id)
}

// StopModel 停止本地部署。平台共用的 YOLO11n 实测服务不允许从这里停止。
func (uc *AdminUsecase) StopModel(ctx context.Context, id string) (*domain.Model, error) {
	m, err := uc.store.GetModel(ctx, id)
	if err != nil {
		return nil, err
	}
	normalizeAccess(m)
	if m.AccessMode != "local" {
		return nil, fmt.Errorf("API 请求方式的模型没有本地部署可停止")
	}
	if isYOLO(m) {
		return nil, fmt.Errorf("「%s」是平台实测视频正在使用的本地推理服务，不能在模型管理中停止", m.Name)
	}
	uc.setDeployStatus(ctx, id, "stopped", "已停止（平台未托管该服务进程，仅标记状态）")
	m.DeployStatus, m.DeployError = "stopped", "已停止（平台未托管该服务进程，仅标记状态）"
	r := RedactModel(*m)
	return &r, nil
}

func (uc *AdminUsecase) TestModel(ctx context.Context, id string) (*ModelTestResult, error) {
	m, err := uc.store.GetModel(ctx, id)
	if err != nil {
		return nil, err
	}
	normalizeAccess(m)
	var res ModelTestResult
	if m.AccessMode == "api" {
		res = probeAPI(m.APIBaseURL, m.APIKey)
	} else {
		ep, proto := defaultLocalEndpoint(m)
		res.Endpoint = ep
		start := time.Now()
		if proto == "openai" && strings.HasPrefix(ep, "http") {
			res = probeAPI(ep, "")
		} else if err := tcpProbe(ep); err != nil {
			res.Status = "failed"
			if ep == "" {
				res.Status = "not_deployed"
			}
			res.Error = err.Error()
		} else {
			res.OK = true
			res.Status = "running"
			res.Detail = "本地服务端口可达（" + proto + "）"
		}
		if res.ElapsedMs == 0 {
			res.ElapsedMs = time.Since(start).Milliseconds()
		}
	}
	uc.setDeployStatus(ctx, id, res.Status, res.Error)
	return &res, nil
}
