
package biz

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
)

func (uc *AdminUsecase) ListPushTargets(ctx context.Context) ([]domain.PushTarget, error) {
	return uc.store.ListPushTargets(ctx)
}

func (uc *AdminUsecase) GetPushTarget(ctx context.Context, id string) (*domain.PushTarget, error) {
	return uc.store.GetPushTarget(ctx, id)
}

func (uc *AdminUsecase) CreatePushTarget(ctx context.Context, t *domain.PushTarget) (*domain.PushTarget, error) {
	t.Name = strings.TrimSpace(t.Name)
	t.Address = strings.TrimSpace(t.Address)
	if t.Name == "" || t.Address == "" {
		return nil, fmt.Errorf("推送地址的名称和地址必填")
	}
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	t.Enabled = true
	if err := uc.store.SavePushTarget(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

func (uc *AdminUsecase) UpdatePushTarget(ctx context.Context, t *domain.PushTarget) (*domain.PushTarget, error) {
	existing, err := uc.store.GetPushTarget(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	t.Name = strings.TrimSpace(t.Name)
	t.Address = strings.TrimSpace(t.Address)
	if t.Name == "" {
		t.Name = existing.Name
	}
	if t.Address == "" {
		t.Address = existing.Address
	}
	if t.Name == "" || t.Address == "" {
		return nil, fmt.Errorf("推送地址的名称和地址必填")
	}
	t.CreatedAt = existing.CreatedAt
	t.Enabled = existing.Enabled
	if err := uc.store.SavePushTarget(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

func (uc *AdminUsecase) SetPushTargetEnabled(ctx context.Context, id string, enabled bool) (*domain.PushTarget, error) {
	t, err := uc.store.GetPushTarget(ctx, id)
	if err != nil {
		return nil, err
	}
	t.Enabled = enabled
	if err := uc.store.SavePushTarget(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

func (uc *AdminUsecase) DeletePushTarget(ctx context.Context, id string) error {
	return uc.store.DeletePushTarget(ctx, id)
}
