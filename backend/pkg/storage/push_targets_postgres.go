package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

func (s *PostgresStore) ListPushTargets(ctx context.Context) ([]domain.PushTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, address, enabled, COALESCE(remark,''), created_at, updated_at FROM push_targets ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.PushTarget{}
	for rows.Next() {
		var t domain.PushTarget
		if err := rows.Scan(&t.ID, &t.Name, &t.Address, &t.Enabled, &t.Remark, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetPushTarget(ctx context.Context, id string) (*domain.PushTarget, error) {
	var t domain.PushTarget
	err := s.db.QueryRowContext(ctx, `SELECT id, name, address, enabled, COALESCE(remark,''), created_at, updated_at FROM push_targets WHERE id=$1`, id).
		Scan(&t.ID, &t.Name, &t.Address, &t.Enabled, &t.Remark, &t.CreatedAt, &t.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("push target %s not found", id)
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *PostgresStore) SavePushTarget(ctx context.Context, t *domain.PushTarget) error {
	now := time.Now().UTC()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `
INSERT INTO push_targets(id, name, address, enabled, remark, created_at, updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name, address=EXCLUDED.address, enabled=EXCLUDED.enabled, remark=EXCLUDED.remark, updated_at=EXCLUDED.updated_at`,
		t.ID, t.Name, t.Address, t.Enabled, t.Remark, t.CreatedAt, t.UpdatedAt)
	return err
}

func (s *PostgresStore) DeletePushTarget(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_targets WHERE id=$1`, id)
	return err
}
