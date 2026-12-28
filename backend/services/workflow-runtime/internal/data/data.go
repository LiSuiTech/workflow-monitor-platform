package data

import (
	"fmt"

	"workflow-monitor-platform/pkg/storage"
	"workflow-monitor-platform/services/workflow-runtime/internal/conf"
)

func NewStore(c conf.Data) (storage.Store, error) {
	switch c.Driver {
	case "", "local":
		dir := c.LocalDir
		if dir == "" {
			dir = "./data/admin-store"
		}
		return storage.NewLocalStore(dir)
	case "postgres":
		return storage.NewPostgresStore(c.PostgresDSN)
	default:
		return nil, fmt.Errorf("unknown data driver %q (use local or postgres)", c.Driver)
	}
}

func NewRuntimeState(c conf.Data) (storage.RuntimeState, error) {
	switch c.RuntimeState {
	case "", "memory":
		return storage.NewMemoryState(), nil
	case "redis":
		return storage.NewRedisState(c.RedisAddr)
	default:
		return nil, fmt.Errorf("unknown runtime_state %q (use memory or redis)", c.RuntimeState)
	}
}
