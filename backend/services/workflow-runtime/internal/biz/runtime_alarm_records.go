package biz

import (
	"context"
	"strings"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
)

// 告警记录的推送状态。
const (
	PushStatusPushed   = "pushed"   // 已成功推送
	PushStatusFailed   = "failed"   // 推送失败
	PushStatusSkipped  = "skipped"  // 未配置/未选择/停用推送地址，跳过推送
	PushStatusRecorded = "recorded" // 仅记录，流程没有推送节点或推送组件未启用
)

func (uc *RuntimeUsecase) alarmRecords() storage.AlarmRecordStore {
	if rs, ok := uc.store.(storage.AlarmRecordStore); ok {
		return rs
	}
	return nil
}

// recordAlarms 把告警写入持久化告警记录表 alarm_records（含实例/流程/设备名称与检测目标）。
func (uc *RuntimeUsecase) recordAlarms(ctx context.Context, inst *domain.WorkflowInstance, alarms []domain.AlarmEvent, detections []domain.Detection) {
	rs := uc.alarmRecords()
	if rs == nil {
		return
	}
	for i := range alarms {
		_ = rs.SaveAlarmRecord(ctx, &alarms[i], detections)
	}
}

func (uc *RuntimeUsecase) recordAlarmPush(ctx context.Context, alarmID, target, status, pushErr string) {
	rs := uc.alarmRecords()
	if rs == nil {
		return
	}
	_ = rs.UpdateAlarmRecordPush(ctx, alarmID, target, status, pushErr)
}

func isPushSkippedReason(msg string) bool {
	for _, k := range []string{"未选择推送地址", "未配置", "已停用", "推送地址为空", "不存在或已删除"} {
		if strings.Contains(msg, k) {
			return true
		}
	}
	return false
}

// pushTargetLabel 生成记录用的推送目标描述：名称（地址）。
func pushTargetLabel(name, address string) string {
	name = strings.TrimSpace(name)
	address = strings.TrimSpace(address)
	switch {
	case name != "" && address != "":
		return name + "（" + address + "）"
	case name != "":
		return name
	default:
		return address
	}
}
