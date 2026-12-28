package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"workflow-monitor-platform/pkg/domain"
)

// RedisState 运行状态 Redis 实现。
type RedisState struct {
	rdb *redis.Client
}

func NewRedisState(addr string) (*RedisState, error) {
	rdb := redis.NewClient(&redis.Options{
		Addr:         addr,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("redis ping: %w", err)
	}
	return &RedisState{rdb: rdb}, nil
}

func (s *RedisState) Close() error { return s.rdb.Close() }

func instKey(id string) string { return "wm:inst:" + id }

func (s *RedisState) GetInstanceState(ctx context.Context, instanceID string) (*domain.WorkflowInstance, error) {
	raw, err := s.rdb.Get(ctx, instKey(instanceID)).Bytes()
	if err == redis.Nil {
		return nil, fmt.Errorf("instance state %s not found", instanceID)
	}
	if err != nil {
		return nil, err
	}
	var inst domain.WorkflowInstance
	if err := json.Unmarshal(raw, &inst); err != nil {
		return nil, err
	}
	return &inst, nil
}

func (s *RedisState) PutInstanceState(ctx context.Context, inst *domain.WorkflowInstance) error {
	b, err := json.Marshal(inst)
	if err != nil {
		return err
	}
	return s.rdb.Set(ctx, instKey(inst.ID), b, 0).Err()
}

func (s *RedisState) mutate(ctx context.Context, instanceID string, fn func(*domain.WorkflowInstance) error) error {
	inst, err := s.GetInstanceState(ctx, instanceID)
	if err != nil {
		return err
	}
	if err := fn(inst); err != nil {
		return err
	}
	inst.UpdatedAt = time.Now().UTC()
	return s.PutInstanceState(ctx, inst)
}

func (s *RedisState) SetROI(ctx context.Context, instanceID string, roi *domain.ROIRuntimeState) error {
	return s.mutate(ctx, instanceID, func(inst *domain.WorkflowInstance) error {
		inst.ROIState = roi
		return nil
	})
}

func (s *RedisState) SetLabels(ctx context.Context, instanceID string, labels []string) error {
	return s.mutate(ctx, instanceID, func(inst *domain.WorkflowInstance) error {
		inst.ActiveLabels = append([]string(nil), labels...)
		return nil
	})
}

func (s *RedisState) SetScopeOpen(ctx context.Context, instanceID string, open bool) error {
	return s.mutate(ctx, instanceID, func(inst *domain.WorkflowInstance) error {
		inst.ScopeOpen = open
		return nil
	})
}

func (s *RedisState) SetModelOverrides(ctx context.Context, instanceID string, overrides map[string]string) error {
	return s.mutate(ctx, instanceID, func(inst *domain.WorkflowInstance) error {
		inst.ModelOverrides = overrides
		return nil
	})
}

func (s *RedisState) DeleteInstanceState(ctx context.Context, instanceID string) error {
	return s.rdb.Del(ctx, instKey(instanceID)).Err()
}
