package biz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"workflow-monitor-platform/pkg/domain"
)

// ApplyPublishedWorkflow updates running instances of workflowID to the latest
// published version and reloads their workers. Stopped instances are left
// stopped and keep their previous snapshot. ROI state, labels and devices on a
// running instance are preserved.
func (uc *RuntimeUsecase) ApplyPublishedWorkflow(ctx context.Context, workflowID string) (int, error) {
	if workflowID == "" {
		return 0, nil
	}
	items, err := uc.store.ListInstances(ctx)
	if err != nil {
		return 0, err
	}
	updated := 0
	for i := range items {
		if items[i].WorkflowID != workflowID || items[i].Status != domain.InstanceRunning {
			continue
		}
		changed, err := uc.adoptPublishedVersion(ctx, items[i].ID, true)
		if err != nil {
			return updated, err
		}
		if changed {
			updated++
		}
	}
	return updated, nil
}

// SyncRunningPublishedVersions applies the latest published version to every
// running instance whose snapshot is behind that version.
func (uc *RuntimeUsecase) SyncRunningPublishedVersions(ctx context.Context) error {
	items, err := uc.store.ListInstances(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range items {
		if items[i].Status != domain.InstanceRunning || seen[items[i].WorkflowID] {
			continue
		}
		seen[items[i].WorkflowID] = true
		if _, err := uc.ApplyPublishedWorkflow(ctx, items[i].WorkflowID); err != nil {
			uc.reportError(err)
		}
	}
	return nil
}

// ResumeRunningInstances restarts workers for instances that are still marked
// running after a runtime process restart. Stopped instances are not started.
// A running instance that is behind the latest published version adopts it
// before its workers start, without changing ROI, labels or devices.
func (uc *RuntimeUsecase) ResumeRunningInstances(ctx context.Context) error {
	items, err := uc.store.ListInstances(ctx)
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].Status != domain.InstanceRunning {
			continue
		}
		if _, err := uc.adoptPublishedVersion(ctx, items[i].ID, false); err != nil {
			uc.reportError(err)
		}
		inst, err := uc.GetInstance(ctx, items[i].ID)
		if err != nil {
			uc.reportError(err)
			continue
		}
		if inst.Status != domain.InstanceRunning {
			continue
		}
		uc.scheduler.Register(inst)
		if err := uc.startWorkers(inst); err != nil {
			uc.reportError(err)
			inst.Status = domain.InstanceFailed
			inst.UpdatedAt = time.Now().UTC()
			_ = uc.persist(ctx, inst)
		}
	}
	return nil
}

// WatchPublishedWorkflows periodically moves running instances onto a newly
// published version of the same workflow. It covers publishes that could not
// notify runtime directly.
func (uc *RuntimeUsecase) WatchPublishedWorkflows(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-uc.workerCtx.Done():
			return
		case <-ticker.C:
			_ = uc.SyncRunningPublishedVersions(ctx)
		}
	}
}

func (uc *RuntimeUsecase) adoptPublishedVersion(ctx context.Context, instanceID string, reloadWorkers bool) (bool, error) {
	// Serialize worker reloads per instance. The frame lock is only held while
	// the snapshot is updated and is released before workers are stopped:
	// stopWorkers waits for the inference goroutine, which may be blocked on
	// frameLock inside ProcessVideoFrame, so holding frameLock across
	// stopWorkers deadlocks and leaves the instance without workers.
	reload := uc.reloadLock(instanceID)
	reload.Lock()
	defer reload.Unlock()

	inst, err := uc.GetInstance(ctx, instanceID)
	if err != nil {
		return false, err
	}
	if inst.Status != domain.InstanceRunning {
		return false, nil
	}
	wfID, ver, graph, err := uc.resolvePublished(ctx, inst.WorkflowID)
	if err != nil {
		return false, err
	}
	if inst.WorkflowVer >= ver && sameGraph(inst.GraphSnapshot, graph) {
		return false, nil
	}
	if inst.WorkflowVer > ver {
		return false, nil
	}

	// Re-read immediately before writing so a concurrent ROI, label or device
	// change is not overwritten by this version update.
	latest, err := uc.GetInstance(ctx, instanceID)
	if err != nil {
		return false, err
	}
	if latest.Status != domain.InstanceRunning {
		return false, nil
	}
	if !reloadWorkers {
		latest.WorkflowID = wfID
		latest.WorkflowVer = ver
		latest.GraphSnapshot = cloneGraph(graph)
		latest.UpdatedAt = time.Now().UTC()
		if err := uc.persist(ctx, latest); err != nil {
			return false, err
		}
		return true, nil
	}

	// 先在带新 graph/version 的临时实例对象上启动 worker，成功后再持久化；
	// 若写库前启动失败则不推进持久化的 WorkflowVer，WatchPublishedWorkflows 下轮仍会重试。
	next := *latest
	next.WorkflowID = wfID
	next.WorkflowVer = ver
	next.GraphSnapshot = cloneGraph(graph)
	next.UpdatedAt = time.Now().UTC()

	uc.stopWorkers(latest.ID)
	// A concurrent stop must win: never restart workers of an instance that
	// is no longer running.
	current, err := uc.GetInstance(ctx, instanceID)
	if err != nil {
		return false, err
	}
	if current.Status != domain.InstanceRunning {
		return false, nil
	}
	if err := uc.startWorkers(&next); err != nil {
		// 回滚旧版本 worker；旧 worker 也起不来时将实例标记为 failed 而不是假 running。
		if rbErr := uc.startWorkers(latest); rbErr != nil {
			failed := *latest
			failed.Status = domain.InstanceFailed
			failed.UpdatedAt = time.Now().UTC()
			_ = uc.persist(ctx, &failed)
			return false, errors.Join(err, fmt.Errorf("rollback previous workers: %w", rbErr))
		}
		return false, err
	}
	if err := uc.persist(ctx, &next); err != nil {
		uc.stopWorkers(latest.ID)
		_ = uc.startWorkers(latest)
		return false, err
	}
	return true, nil
}

func sameGraph(a, b domain.WorkflowGraph) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return string(ab) == string(bb)
}
