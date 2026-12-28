package biz

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/engine"
	"workflow-monitor-platform/pkg/storage"
)

// NewModelResolver 让规则链节点按模型库的接入方式（本地部署 / API 请求）找到模型服务。
func NewModelResolver(store storage.Store) engine.ModelResolver {
	return func(kind, id string) (*engine.ModelEndpoint, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var alg *domain.Algorithm
		if kind == "algorithm" {
			a, err := store.GetAlgorithm(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("算法不存在：%s", id)
			}
			alg = a
			id = a.ModelID
			if id == "" {
				return nil, fmt.Errorf("算法「%s」未绑定模型", a.Name)
			}
		}
		m, err := store.GetModel(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("模型不存在：%s", id)
		}
		ep := &engine.ModelEndpoint{
			ModelID: m.ID, ModelName: m.Name, Framework: m.Framework, Enabled: m.Enabled,
			AccessMode: m.AccessMode,
		}
		if ep.AccessMode != "api" {
			ep.AccessMode = "local"
		}
		if alg != nil {
			ep.AlgorithmID, ep.Algorithm = alg.ID, alg.Name
			if !alg.Enabled {
				ep.ResolveError = "算法「" + alg.Name + "」已停用"
			}
		}
		if ep.AccessMode == "api" {
			ep.Endpoint = m.APIBaseURL
			ep.Protocol = m.APIProtocol
			if ep.Protocol == "" {
				ep.Protocol = "openai"
			}
			ep.ServedModel = m.APIModelName
			ep.APIKey = m.APIKey
			return ep, nil
		}
		ep.Endpoint = m.LocalEndpoint
		ep.Protocol = m.LocalProtocol
		if ep.Endpoint == "" && strings.Contains(strings.ToLower(m.Name+" "+m.URI), "yolo") {
			ep.Endpoint = "host.docker.internal:50051"
			ep.Protocol = "grpc"
		}
		if ep.Protocol == "" && strings.HasPrefix(ep.Endpoint, "http") {
			ep.Protocol = "openai"
		}
		if ep.ServedModel == "" {
			ep.ServedModel = m.APIModelName
		}
		if ep.Endpoint == "" {
			ep.DeployStatus = "not_deployed"
			return ep, nil
		}
		host := ep.Endpoint
		if strings.Contains(host, "://") {
			host = strings.SplitN(host, "://", 2)[1]
			host = strings.SplitN(host, "/", 2)[0]
		}
		if !strings.Contains(host, ":") {
			host += ":80"
		}
		if c, derr := net.DialTimeout("tcp", host, 3*time.Second); derr != nil {
			ep.DeployStatus = "stopped"
		} else {
			_ = c.Close()
			ep.DeployStatus = "running"
		}
		return ep, nil
	}
}
