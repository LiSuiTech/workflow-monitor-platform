package storage

import (
	"context"

	"workflow-monitor-platform/pkg/domain"
)

// Store 业务数据访问。生产使用 PostgreSQL；本地可用 LocalStore。
type Store interface {
	ListAlgorithms(ctx context.Context) ([]domain.Algorithm, error)
	GetAlgorithm(ctx context.Context, id string) (*domain.Algorithm, error)
	SaveAlgorithm(ctx context.Context, a *domain.Algorithm) error
	DeleteAlgorithm(ctx context.Context, id string) error

	ListModels(ctx context.Context) ([]domain.Model, error)
	GetModel(ctx context.Context, id string) (*domain.Model, error)
	SaveModel(ctx context.Context, m *domain.Model) error
	DeleteModel(ctx context.Context, id string) error

	ListDevices(ctx context.Context) ([]domain.Device, error)
	GetDevice(ctx context.Context, id string) (*domain.Device, error)
	SaveDevice(ctx context.Context, d *domain.Device) error
	DeleteDevice(ctx context.Context, id string) error

	ListWorkflows(ctx context.Context) ([]domain.Workflow, error)
	GetWorkflow(ctx context.Context, id string) (*domain.Workflow, error)
	SaveWorkflow(ctx context.Context, w *domain.Workflow) error
	DeleteWorkflow(ctx context.Context, id string) error

	ListWorkflowBindings(ctx context.Context, workflowID string) ([]domain.WorkflowBinding, error)
	GetWorkflowBinding(ctx context.Context, id string) (*domain.WorkflowBinding, error)
	SaveWorkflowBinding(ctx context.Context, b *domain.WorkflowBinding) error
	DeleteWorkflowBinding(ctx context.Context, id string) error

	// 已发布版本快照
	SaveWorkflowVersion(ctx context.Context, v *domain.WorkflowVersion) error
	GetWorkflowVersion(ctx context.Context, workflowID string, version int) (*domain.WorkflowVersion, error)
	GetLatestPublishedVersion(ctx context.Context, workflowID string) (*domain.WorkflowVersion, error)
	ListWorkflowVersions(ctx context.Context, workflowID string) ([]domain.WorkflowVersion, error)
	GetWorkflowVersionByID(ctx context.Context, workflowID, versionID string) (*domain.WorkflowVersion, error)
	UpdateWorkflowVersionMeta(ctx context.Context, workflowID, versionID, name, description string) (*domain.WorkflowVersion, error)
	DeleteWorkflowVersion(ctx context.Context, workflowID, versionID string) error

	ListSkills(ctx context.Context) ([]domain.Skill, error)
	SaveSkill(ctx context.Context, s *domain.Skill) error

	ListInstances(ctx context.Context) ([]domain.WorkflowInstance, error)
	GetInstance(ctx context.Context, id string) (*domain.WorkflowInstance, error)
	SaveInstance(ctx context.Context, inst *domain.WorkflowInstance) error
	DeleteInstance(ctx context.Context, id string) error

	SaveAlarm(ctx context.Context, a *domain.AlarmEvent) error
	ListAlarms(ctx context.Context, instanceID string, limit int) ([]domain.AlarmEvent, error)

	SaveROIImage(ctx context.Context, id, contentType string, data []byte) error
	GetROIImage(ctx context.Context, id string) (contentType string, data []byte, err error)

	GetPlatformSetting(ctx context.Context, key string) (string, error)
	SetPlatformSetting(ctx context.Context, key, value string) error

	ListPushTargets(ctx context.Context) ([]domain.PushTarget, error)
	GetPushTarget(ctx context.Context, id string) (*domain.PushTarget, error)
	SavePushTarget(ctx context.Context, t *domain.PushTarget) error
	DeletePushTarget(ctx context.Context, id string) error
}

// RuntimeState 运行状态。生产使用 Redis；本地可用 MemoryState。
type RuntimeState interface {
	GetInstanceState(ctx context.Context, instanceID string) (*domain.WorkflowInstance, error)
	PutInstanceState(ctx context.Context, inst *domain.WorkflowInstance) error
	SetROI(ctx context.Context, instanceID string, roi *domain.ROIRuntimeState) error
	SetLabels(ctx context.Context, instanceID string, labels []string) error
	SetScopeOpen(ctx context.Context, instanceID string, open bool) error
	SetModelOverrides(ctx context.Context, instanceID string, overrides map[string]string) error
	DeleteInstanceState(ctx context.Context, instanceID string) error
}
