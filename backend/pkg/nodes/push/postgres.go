package push

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// PostgresStore uses SELECT FOR UPDATE SKIP LOCKED so multiple runtime replicas
// can claim disjoint deliveries without an external queue.
type PostgresStore struct{ DB *sql.DB }

func (s *PostgresStore) Enqueue(ctx context.Context, delivery Delivery, cooldown time.Duration) (accepted bool, err error) {
	if err := delivery.Validate(); err != nil {
		return false, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() {
		if !accepted {
			_ = tx.Rollback()
		}
	}()
	now := time.Now()
	if delivery.NextAttemptAt.IsZero() {
		delivery.NextAttemptAt = now
	}
	headers, err := json.Marshal(delivery.Headers)
	if err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO alert_deliveries
			(id, dedup_key, endpoint, payload, headers, status, attempts, max_attempts, retry_interval_ms, next_attempt_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'pending', 0, $6, $7, $8, $9, $9)
		ON CONFLICT (id) DO NOTHING`, delivery.ID, delivery.DedupKey, delivery.Endpoint, delivery.Payload, headers, delivery.MaxAttempts, delivery.RetryIntervalMS, delivery.NextAttemptAt, now)
	if err != nil {
		return false, err
	}
	if rows, err := result.RowsAffected(); err != nil || rows == 0 {
		return false, err
	}
	if cooldown > 0 {
		var key string
		err = tx.QueryRowContext(ctx, `
			INSERT INTO alert_cooldowns (dedup_key, expires_at) VALUES ($1, $2)
			ON CONFLICT (dedup_key) DO UPDATE SET expires_at = EXCLUDED.expires_at
			WHERE alert_cooldowns.expires_at <= $3
			RETURNING dedup_key`, delivery.DedupKey, now.Add(cooldown), now).Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *PostgresStore) ClaimDue(ctx context.Context, now time.Time, limit int) ([]Delivery, error) {
	if limit <= 0 {
		limit = 20
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		SELECT id, dedup_key, endpoint, payload, headers, status, attempts, max_attempts, retry_interval_ms,
		       next_attempt_at, last_error, created_at, updated_at, completed_at
		FROM alert_deliveries
		WHERE status IN ('pending', 'running') AND next_attempt_at <= $1
		ORDER BY next_attempt_at, id
		LIMIT $2
		FOR UPDATE SKIP LOCKED`, now, limit)
	if err != nil {
		return nil, err
	}
	deliveries := make([]Delivery, 0)
	for rows.Next() {
		delivery, err := scanDelivery(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		deliveries = append(deliveries, delivery)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range deliveries {
		_, err := tx.ExecContext(ctx, `
			UPDATE alert_deliveries
			SET status = 'running', attempts = attempts + 1, updated_at = $2
			WHERE id = $1`, deliveries[i].ID, now)
		if err != nil {
			return nil, err
		}
		deliveries[i].Status = StatusRunning
		deliveries[i].Attempts++
		deliveries[i].UpdatedAt = now
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return deliveries, nil
}

func (s *PostgresStore) MarkSucceeded(ctx context.Context, id string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alert_deliveries SET status = 'succeeded', completed_at = $2, updated_at = $2, last_error = '' WHERE id = $1`, id, at)
	return err
}

func (s *PostgresStore) MarkRetry(ctx context.Context, id string, next time.Time, message string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alert_deliveries SET status = 'pending', next_attempt_at = $2, last_error = $3, updated_at = $4 WHERE id = $1`, id, next, message, time.Now())
	return err
}

func (s *PostgresStore) MarkDead(ctx context.Context, id string, at time.Time, message string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alert_deliveries SET status = 'dead', completed_at = $2, updated_at = $2, last_error = $3 WHERE id = $1`, id, at, message)
	return err
}

type scanner interface{ Scan(...any) error }

func scanDelivery(row scanner) (Delivery, error) {
	var delivery Delivery
	var headers []byte
	var completedAt sql.NullTime
	err := row.Scan(&delivery.ID, &delivery.DedupKey, &delivery.Endpoint, &delivery.Payload, &headers, &delivery.Status, &delivery.Attempts, &delivery.MaxAttempts, &delivery.RetryIntervalMS, &delivery.NextAttemptAt, &delivery.LastError, &delivery.CreatedAt, &delivery.UpdatedAt, &completedAt)
	if err != nil {
		return Delivery{}, err
	}
	if err := json.Unmarshal(headers, &delivery.Headers); err != nil {
		return Delivery{}, err
	}
	if completedAt.Valid {
		delivery.CompletedAt = &completedAt.Time
	}
	return delivery, nil
}
