package storage

import (
        "context"
        "encoding/json"
        "fmt"
        "os"
        "path/filepath"
        "sync"
        "time"

        "workflow-monitor-platform/pkg/domain"
)

// LocalStore 基于 JSON 文件的本地业务存储。
// 仅用于本机无 PostgreSQL 时的开发测试，不是生产选型。
type LocalStore struct {
        mu   sync.RWMutex
        dir  string
        data *localData
}

type localData struct {
	Algorithms       []domain.Algorithm        `json:"algorithms"`
	Models           []domain.Model            `json:"models"`
	Devices          []domain.Device           `json:"devices"`
	Workflows        []domain.Workflow         `json:"workflows"`
	WorkflowBindings []domain.WorkflowBinding  `json:"workflow_bindings"`
	WorkflowVersions []domain.WorkflowVersion  `json:"workflow_versions"`
	Skills           []domain.Skill            `json:"skills"`
	Instances        []domain.WorkflowInstance `json:"instances"`
	Alarms           []domain.AlarmEvent       `json:"alarms"`
	PushTargets      []domain.PushTarget       `json:"push_targets"`
	PlatformSettings map[string]string        `json:"platform_settings"`
}

func NewLocalStore(dir string) (*LocalStore, error) {
        if err := os.MkdirAll(dir, 0o755); err != nil {
                return nil, err
        }
        s := &LocalStore{dir: dir, data: &localData{}}
        _ = s.load()
        return s, nil
}

func (s *LocalStore) path() string { return filepath.Join(s.dir, "store.json") }

// reload 从磁盘重新加载，便于本机 admin/runtime 双进程共享同一 local_dir。
// 生产使用 PostgreSQL 时不依赖该行为。
func (s *LocalStore) reload() {
        _ = s.load()
}

func (s *LocalStore) load() error {
        b, err := os.ReadFile(s.path())
        if err != nil {
                if os.IsNotExist(err) {
                        return nil
                }
                return err
        }
        var data localData
        if err := json.Unmarshal(b, &data); err != nil {
                return err
        }
        s.data = &data
        return nil
}

func (s *LocalStore) persist() error {
        b, err := json.MarshalIndent(s.data, "", "  ")
        if err != nil {
                return err
        }
        tmp := s.path() + ".tmp"
        if err := os.WriteFile(tmp, b, 0o644); err != nil {
                return err
        }
        return os.Rename(tmp, s.path())
}

func (s *LocalStore) ListAlgorithms(context.Context) ([]domain.Algorithm, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        return append([]domain.Algorithm(nil), s.data.Algorithms...), nil
}
func (s *LocalStore) GetAlgorithm(_ context.Context, id string) (*domain.Algorithm, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        for i := range s.data.Algorithms {
                if s.data.Algorithms[i].ID == id {
                        a := s.data.Algorithms[i]
                        return &a, nil
                }
        }
        return nil, fmt.Errorf("algorithm %s not found", id)
}
func (s *LocalStore) SaveAlgorithm(_ context.Context, a *domain.Algorithm) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        now := time.Now().UTC()
        if a.CreatedAt.IsZero() {
                a.CreatedAt = now
        }
        a.UpdatedAt = now
        for i := range s.data.Algorithms {
                if s.data.Algorithms[i].ID == a.ID {
                        s.data.Algorithms[i] = *a
                        return s.persist()
                }
        }
        s.data.Algorithms = append(s.data.Algorithms, *a)
        return s.persist()
}
func (s *LocalStore) DeleteAlgorithm(_ context.Context, id string) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        out := s.data.Algorithms[:0]
        for _, a := range s.data.Algorithms {
                if a.ID != id {
                        out = append(out, a)
                }
        }
        s.data.Algorithms = out
        return s.persist()
}

func (s *LocalStore) ListModels(context.Context) ([]domain.Model, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        return append([]domain.Model(nil), s.data.Models...), nil
}
func (s *LocalStore) GetModel(_ context.Context, id string) (*domain.Model, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        for i := range s.data.Models {
                if s.data.Models[i].ID == id {
                        m := s.data.Models[i]
                        return &m, nil
                }
        }
        return nil, fmt.Errorf("model %s not found", id)
}
func (s *LocalStore) SaveModel(_ context.Context, m *domain.Model) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        now := time.Now().UTC()
        if m.CreatedAt.IsZero() {
                m.CreatedAt = now
        }
        m.UpdatedAt = now
        for i := range s.data.Models {
                if s.data.Models[i].ID == m.ID {
                        s.data.Models[i] = *m
                        return s.persist()
                }
        }
        s.data.Models = append(s.data.Models, *m)
        return s.persist()
}
func (s *LocalStore) SetModelDeployStatus(_ context.Context, id, status, errMsg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	for i := range s.data.Models {
		if s.data.Models[i].ID == id {
			s.data.Models[i].DeployStatus = status
			s.data.Models[i].DeployError = errMsg
			return s.persist()
		}
	}
	return fmt.Errorf("model %s not found", id)
}

func (s *LocalStore) DeleteModel(_ context.Context, id string) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        out := s.data.Models[:0]
        for _, m := range s.data.Models {
                if m.ID != id {
                        out = append(out, m)
                }
        }
        s.data.Models = out
        return s.persist()
}

func (s *LocalStore) ListDevices(context.Context) ([]domain.Device, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        return append([]domain.Device(nil), s.data.Devices...), nil
}
func (s *LocalStore) GetDevice(_ context.Context, id string) (*domain.Device, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        for i := range s.data.Devices {
                if s.data.Devices[i].ID == id {
                        d := s.data.Devices[i]
                        return &d, nil
                }
        }
        return nil, fmt.Errorf("device %s not found", id)
}
func (s *LocalStore) SaveDevice(_ context.Context, d *domain.Device) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        now := time.Now().UTC()
        if d.CreatedAt.IsZero() {
                d.CreatedAt = now
        }
        d.UpdatedAt = now
        for i := range s.data.Devices {
                if s.data.Devices[i].ID == d.ID {
                        s.data.Devices[i] = *d
                        return s.persist()
                }
        }
        s.data.Devices = append(s.data.Devices, *d)
        return s.persist()
}
func (s *LocalStore) DeleteDevice(_ context.Context, id string) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        out := s.data.Devices[:0]
        for _, d := range s.data.Devices {
                if d.ID != id {
                        out = append(out, d)
                }
        }
        s.data.Devices = out
        return s.persist()
}

func (s *LocalStore) ListWorkflows(context.Context) ([]domain.Workflow, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        return append([]domain.Workflow(nil), s.data.Workflows...), nil
}
func (s *LocalStore) GetWorkflow(_ context.Context, id string) (*domain.Workflow, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        for i := range s.data.Workflows {
                if s.data.Workflows[i].ID == id {
                        w := s.data.Workflows[i]
                        return &w, nil
                }
        }
        return nil, fmt.Errorf("workflow %s not found", id)
}
func (s *LocalStore) SaveWorkflow(_ context.Context, w *domain.Workflow) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        now := time.Now().UTC()
        if w.CreatedAt.IsZero() {
                w.CreatedAt = now
        }
        w.UpdatedAt = now
        for i := range s.data.Workflows {
                if s.data.Workflows[i].ID == w.ID {
                        s.data.Workflows[i] = *w
                        return s.persist()
                }
        }
        s.data.Workflows = append(s.data.Workflows, *w)
        return s.persist()
}
func (s *LocalStore) DeleteWorkflow(_ context.Context, id string) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        out := s.data.Workflows[:0]
        for _, w := range s.data.Workflows {
                if w.ID != id {
                        out = append(out, w)
                }
        }
        s.data.Workflows = out
        versions := s.data.WorkflowVersions[:0]
        for _, v := range s.data.WorkflowVersions {
                if v.WorkflowID != id {
                        versions = append(versions, v)
                }
        }
        s.data.WorkflowVersions = versions
        bindings := s.data.WorkflowBindings[:0]
        for _, b := range s.data.WorkflowBindings {
                if b.WorkflowID != id {
                        bindings = append(bindings, b)
                }
        }
        s.data.WorkflowBindings = bindings
        return s.persist()
}

func (s *LocalStore) ListSkills(context.Context) ([]domain.Skill, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        return append([]domain.Skill(nil), s.data.Skills...), nil
}
func (s *LocalStore) SaveSkill(_ context.Context, sk *domain.Skill) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        for i := range s.data.Skills {
                if s.data.Skills[i].ID == sk.ID {
                        s.data.Skills[i] = *sk
                        return s.persist()
                }
        }
        s.data.Skills = append(s.data.Skills, *sk)
        return s.persist()
}

func (s *LocalStore) ListInstances(context.Context) ([]domain.WorkflowInstance, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        return append([]domain.WorkflowInstance(nil), s.data.Instances...), nil
}
func (s *LocalStore) GetInstance(_ context.Context, id string) (*domain.WorkflowInstance, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        for i := range s.data.Instances {
                if s.data.Instances[i].ID == id {
                        inst := s.data.Instances[i]
                        return &inst, nil
                }
        }
        return nil, fmt.Errorf("instance %s not found", id)
}
func (s *LocalStore) SaveInstance(_ context.Context, inst *domain.WorkflowInstance) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        now := time.Now().UTC()
        if inst.CreatedAt.IsZero() {
                inst.CreatedAt = now
        }
        inst.UpdatedAt = now
        for i := range s.data.Instances {
                if s.data.Instances[i].ID == inst.ID {
                        s.data.Instances[i] = *inst
                        return s.persist()
                }
        }
        s.data.Instances = append(s.data.Instances, *inst)
        return s.persist()
}
func (s *LocalStore) DeleteInstance(_ context.Context, id string) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        out := s.data.Instances[:0]
        for _, inst := range s.data.Instances {
                if inst.ID != id {
                        out = append(out, inst)
                }
        }
        s.data.Instances = out
        return s.persist()
}

func (s *LocalStore) SaveAlarm(_ context.Context, a *domain.AlarmEvent) error {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        s.data.Alarms = append(s.data.Alarms, *a)
        return s.persist()
}
func (s *LocalStore) ListAlarms(_ context.Context, instanceID string, limit int) ([]domain.AlarmEvent, error) {
        s.mu.Lock(); defer s.mu.Unlock()
        s.reload()
        out := make([]domain.AlarmEvent, 0)
        for i := len(s.data.Alarms) - 1; i >= 0; i-- {
                a := s.data.Alarms[i]
                if instanceID != "" && a.InstanceID != instanceID {
                        continue
                }
                out = append(out, a)
                if limit > 0 && len(out) >= limit {
                        break
                }
        }
        return out, nil
}

// MemoryState 本地运行状态（替代 Redis）。
type MemoryState struct {
        mu    sync.RWMutex
        items map[string]*domain.WorkflowInstance
}

func NewMemoryState() *MemoryState {
        return &MemoryState{items: map[string]*domain.WorkflowInstance{}}
}

func (m *MemoryState) GetInstanceState(_ context.Context, id string) (*domain.WorkflowInstance, error) {
        m.mu.RLock(); defer m.mu.RUnlock()
        inst, ok := m.items[id]
        if !ok {
                return nil, fmt.Errorf("instance state %s not found", id)
        }
        cp := *inst
        return &cp, nil
}

func (m *MemoryState) PutInstanceState(_ context.Context, inst *domain.WorkflowInstance) error {
        m.mu.Lock(); defer m.mu.Unlock()
        cp := *inst
        m.items[inst.ID] = &cp
        return nil
}

func (m *MemoryState) SetROI(ctx context.Context, instanceID string, roi *domain.ROIRuntimeState) error {
        m.mu.Lock(); defer m.mu.Unlock()
        inst, ok := m.items[instanceID]
        if !ok {
                return fmt.Errorf("instance state %s not found", instanceID)
        }
        inst.ROIState = roi
        inst.UpdatedAt = time.Now().UTC()
        return nil
}

func (m *MemoryState) SetLabels(_ context.Context, instanceID string, labels []string) error {
        m.mu.Lock(); defer m.mu.Unlock()
        inst, ok := m.items[instanceID]
        if !ok {
                return fmt.Errorf("instance state %s not found", instanceID)
        }
        inst.ActiveLabels = append([]string(nil), labels...)
        inst.UpdatedAt = time.Now().UTC()
        return nil
}

func (m *MemoryState) SetScopeOpen(_ context.Context, instanceID string, open bool) error {
        m.mu.Lock(); defer m.mu.Unlock()
        inst, ok := m.items[instanceID]
        if !ok {
                return fmt.Errorf("instance state %s not found", instanceID)
        }
        inst.ScopeOpen = open
        inst.UpdatedAt = time.Now().UTC()
        return nil
}

func (m *MemoryState) SetModelOverrides(_ context.Context, instanceID string, overrides map[string]string) error {
        m.mu.Lock(); defer m.mu.Unlock()
        inst, ok := m.items[instanceID]
        if !ok {
                return fmt.Errorf("instance state %s not found", instanceID)
        }
        inst.ModelOverrides = overrides
        inst.UpdatedAt = time.Now().UTC()
        return nil
}


func (m *MemoryState) DeleteInstanceState(_ context.Context, instanceID string) error {
	m.mu.Lock(); defer m.mu.Unlock()
	delete(m.items, instanceID)
	return nil
}


func (s *LocalStore) SaveWorkflowVersion(_ context.Context, v *domain.WorkflowVersion) error {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	for i := range s.data.WorkflowVersions {
		if s.data.WorkflowVersions[i].WorkflowID == v.WorkflowID && s.data.WorkflowVersions[i].Version == v.Version {
			s.data.WorkflowVersions[i] = *v
			return s.persist()
		}
	}
	s.data.WorkflowVersions = append(s.data.WorkflowVersions, *v)
	return s.persist()
}

func (s *LocalStore) GetWorkflowVersion(_ context.Context, workflowID string, version int) (*domain.WorkflowVersion, error) {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	for i := range s.data.WorkflowVersions {
		if s.data.WorkflowVersions[i].WorkflowID == workflowID && s.data.WorkflowVersions[i].Version == version {
			cp := s.data.WorkflowVersions[i]
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("workflow version %s@%d not found", workflowID, version)
}

func (s *LocalStore) GetLatestPublishedVersion(_ context.Context, workflowID string) (*domain.WorkflowVersion, error) {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	var best *domain.WorkflowVersion
	for i := range s.data.WorkflowVersions {
		v := s.data.WorkflowVersions[i]
		if v.WorkflowID != workflowID || v.PublishedAt.IsZero() {
			continue
		}
		if best == nil || v.Version > best.Version {
			cp := v
			best = &cp
		}
	}
	if best == nil {
		return nil, fmt.Errorf("no published version for workflow %s", workflowID)
	}
	return best, nil
}

func (s *LocalStore) ListWorkflowVersions(_ context.Context, workflowID string) ([]domain.WorkflowVersion, error) {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	out := make([]domain.WorkflowVersion, 0)
	for _, v := range s.data.WorkflowVersions {
		if v.WorkflowID == workflowID {
			out = append(out, v)
		}
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Version > out[i].Version {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (s *LocalStore) GetWorkflowVersionByID(_ context.Context, workflowID, versionID string) (*domain.WorkflowVersion, error) {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	for i := range s.data.WorkflowVersions {
		if s.data.WorkflowVersions[i].WorkflowID == workflowID && s.data.WorkflowVersions[i].ID == versionID {
			cp := s.data.WorkflowVersions[i]
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("workflow version %s not found", versionID)
}

func (s *LocalStore) UpdateWorkflowVersionMeta(_ context.Context, workflowID, versionID, name, description string) (*domain.WorkflowVersion, error) {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	for i := range s.data.WorkflowVersions {
		if s.data.WorkflowVersions[i].WorkflowID == workflowID && s.data.WorkflowVersions[i].ID == versionID {
			s.data.WorkflowVersions[i].Name = name
			s.data.WorkflowVersions[i].Description = description
			cp := s.data.WorkflowVersions[i]
			return &cp, s.persist()
		}
	}
	return nil, fmt.Errorf("workflow version %s not found", versionID)
}

func (s *LocalStore) DeleteWorkflowVersion(_ context.Context, workflowID, versionID string) error {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	for i := range s.data.WorkflowVersions {
		if s.data.WorkflowVersions[i].WorkflowID == workflowID && s.data.WorkflowVersions[i].ID == versionID {
			s.data.WorkflowVersions = append(s.data.WorkflowVersions[:i], s.data.WorkflowVersions[i+1:]...)
			return s.persist()
		}
	}
	return fmt.Errorf("workflow version %s not found", versionID)
}

func (s *LocalStore) ListWorkflowBindings(_ context.Context, workflowID string) ([]domain.WorkflowBinding, error) {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	out := []domain.WorkflowBinding{}
	for _, b := range s.data.WorkflowBindings {
		if workflowID != "" && b.WorkflowID != workflowID { continue }
		bb := b
		for _, d := range s.data.Devices {
			if d.ID == bb.DeviceID {
				bb.DeviceName = d.Name
				bb.DeviceType = d.Type
				break
			}
		}
		out = append(out, bb)
	}
	return out, nil
}

func (s *LocalStore) GetWorkflowBinding(ctx context.Context, id string) (*domain.WorkflowBinding, error) {
	items, err := s.ListWorkflowBindings(ctx, "")
	if err != nil { return nil, err }
	for i := range items {
		if items[i].ID == id { return &items[i], nil }
	}
	return nil, fmt.Errorf("workflow binding %s not found", id)
}

func (s *LocalStore) SaveWorkflowBinding(_ context.Context, b *domain.WorkflowBinding) error {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	now := time.Now().UTC()
	if b.CreatedAt.IsZero() { b.CreatedAt = now }
	b.UpdatedAt = now
	for i := range s.data.WorkflowBindings {
		if s.data.WorkflowBindings[i].ID == b.ID {
			s.data.WorkflowBindings[i] = *b
			return s.persist()
		}
	}
	s.data.WorkflowBindings = append(s.data.WorkflowBindings, *b)
	return s.persist()
}

func (s *LocalStore) DeleteWorkflowBinding(_ context.Context, id string) error {
	s.mu.Lock(); defer s.mu.Unlock()
	s.reload()
	out := s.data.WorkflowBindings[:0]
	for _, b := range s.data.WorkflowBindings {
		if b.ID != id { out = append(out, b) }
	}
	s.data.WorkflowBindings = out
	return s.persist()
}

func (s *LocalStore) SaveROIImage(_ context.Context, id, contentType string, data []byte) error {
	dir := filepath.Join(s.dir, "roi-images")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, id+".bin"), data, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, id+".type"), []byte(contentType), 0o644)
}

func (s *LocalStore) GetROIImage(_ context.Context, id string) (string, []byte, error) {
	dir := filepath.Join(s.dir, "roi-images")
	data, err := os.ReadFile(filepath.Join(dir, id+".bin"))
	if err != nil {
		return "", nil, err
	}
	ct, err := os.ReadFile(filepath.Join(dir, id+".type"))
	if err != nil {
		ct = []byte("application/octet-stream")
	}
	return string(ct), data, nil
}


func (s *LocalStore) GetPlatformSetting(_ context.Context, key string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.reload()
	if s.data.PlatformSettings == nil {
		return "", nil
	}
	return s.data.PlatformSettings[key], nil
}

func (s *LocalStore) SetPlatformSetting(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	if s.data.PlatformSettings == nil {
		s.data.PlatformSettings = map[string]string{}
	}
	s.data.PlatformSettings[key] = value
	return s.persist()
}
