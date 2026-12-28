package evidence

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// ObjectStore is the S3-compatible evidence backend (MinIO in production).
type ObjectStore interface {
	// Enabled reports whether uploads should run. Disabled stores skip I/O.
	Enabled() bool
	Put(ctx context.Context, key string, contentType string, data []byte) error
	// PresignGET returns a time-limited URL when supported; memory store returns a synthetic address.
	PresignGET(ctx context.Context, key string, expiry time.Duration) (string, error)
}

// ObjectKey builds alarms/{workflow_id}/{instance_id}/{alarm_id}/{name}.
func ObjectKey(workflowID, instanceID, alarmID, name string) string {
	return fmt.Sprintf("alarms/%s/%s/%s/%s", workflowID, instanceID, alarmID, name)
}

// ConfigFromEnv reads MinIO settings. Missing endpoint => disabled.
type Config struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
	UseSSL    bool
}

func ConfigFromEnv() Config {
	bucket := strings.TrimSpace(os.Getenv("MINIO_BUCKET"))
	if bucket == "" {
		bucket = "workflow-evidence"
	}
	useSSL := strings.EqualFold(strings.TrimSpace(os.Getenv("MINIO_USE_SSL")), "true") ||
		strings.TrimSpace(os.Getenv("MINIO_USE_SSL")) == "1"
	return Config{
		Endpoint:  strings.TrimSpace(os.Getenv("MINIO_ENDPOINT")),
		AccessKey: strings.TrimSpace(os.Getenv("MINIO_ACCESS_KEY")),
		SecretKey: strings.TrimSpace(os.Getenv("MINIO_SECRET_KEY")),
		Bucket:    bucket,
		UseSSL:    useSSL,
	}
}

func (c Config) Ready() bool {
	return c.Endpoint != "" && c.AccessKey != "" && c.SecretKey != "" && c.Bucket != ""
}
