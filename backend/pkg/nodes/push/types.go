// Package push provides durable, idempotent alert delivery.
package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Status string

const (
	StatusPending   Status = "pending"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusDead      Status = "dead"
)

type Delivery struct {
	ID              string            `json:"id"`
	DedupKey        string            `json:"dedup_key"`
	Endpoint        string            `json:"endpoint"`
	Payload         json.RawMessage   `json:"payload"`
	Headers         map[string]string `json:"headers,omitempty"`
	Status          Status            `json:"status"`
	Attempts        int               `json:"attempts"`
	MaxAttempts     int               `json:"max_attempts"`
	RetryIntervalMS int64             `json:"retry_interval_ms"`
	NextAttemptAt   time.Time         `json:"next_attempt_at"`
	LastError       string            `json:"last_error,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
	CompletedAt     *time.Time        `json:"completed_at,omitempty"`
}

func (d Delivery) Validate() error {
	if strings.TrimSpace(d.ID) == "" || strings.TrimSpace(d.DedupKey) == "" || strings.TrimSpace(d.Endpoint) == "" {
		return errors.New("delivery id, dedup key and endpoint are required")
	}
	if !json.Valid(d.Payload) {
		return errors.New("delivery payload must be valid JSON")
	}
	if d.MaxAttempts <= 0 {
		return errors.New("max_attempts must be positive")
	}
	if d.RetryIntervalMS < 0 {
		return errors.New("retry_interval_ms cannot be negative")
	}
	return nil
}

type Store interface {
	// Enqueue returns false for an existing delivery ID or an active cooldown.
	Enqueue(context.Context, Delivery, time.Duration) (bool, error)
	ClaimDue(context.Context, time.Time, int) ([]Delivery, error)
	MarkSucceeded(context.Context, string, time.Time) error
	MarkRetry(context.Context, string, time.Time, string) error
	MarkDead(context.Context, string, time.Time, string) error
}

type Sender interface {
	Send(context.Context, Delivery) error
}

type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return fmt.Sprintf("permanent delivery error: %v", e.Err) }
func (e *PermanentError) Unwrap() error { return e.Err }

func IsPermanent(err error) bool {
	var target *PermanentError
	return errors.As(err, &target)
}
