package alarm

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/roi"
)

// GateInput 告警门控输入。
type GateInput struct {
	InstanceID      string
	WorkflowID      string
	DeviceID        string
	Detections      []domain.Detection
	ROIOpen         bool
	ScopeOpen       bool
	ROIBox          *domain.BBox
	ROIPolygon      []domain.Point
	MappingOK       bool
	MonitorHosts    []string
	MonitorServices []string
	Now             time.Time
}

// GateOutput 门控输出：展示用检测保持不变，告警单独产出。
type GateOutput struct {
	DisplayDetections []domain.Detection
	Alarms            []domain.AlarmEvent
	SuppressedReason  string
}

// Evaluate 实现 N10：
// - 范围关闭：可识别/展示，不告警
// - 映射失败：不识别告警（调用方应清空或标记）
// - 范围打开：仅命中范围内的目标告警
func Evaluate(in GateInput) GateOutput {
	out := GateOutput{DisplayDetections: append([]domain.Detection(nil), in.Detections...)}

	if !in.MappingOK {
		out.SuppressedReason = "roi_mapping_failed"
		out.Alarms = nil
		// 映射失败时该帧不按错误框识别告警；展示也可清空由上层决定
		return out
	}

	scopeOpen := in.ROIOpen || in.ScopeOpen
	if !scopeOpen {
		out.SuppressedReason = "scope_closed"
		return out
	}

	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}

	for _, d := range in.Detections {
		hit := true
		if in.ROIOpen {
			hit = roi.Intersects(d.BBox, in.ROIBox, in.ROIPolygon)
		}
		if hit && d.Algorithm == "servermon" {
			hit = monitorScopeHit(d, in.DeviceID, in.MonitorHosts, in.MonitorServices)
		}
		if !hit {
			continue
		}
		evidence := make(map[string]any, len(d.Evidence))
		for key, value := range d.Evidence {
			evidence[key] = value
		}
		out.Alarms = append(out.Alarms, domain.AlarmEvent{
			ID:         uuid.NewString(),
			InstanceID: in.InstanceID,
			WorkflowID: in.WorkflowID,
			DeviceID:   in.DeviceID,
			Label:      d.Label,
			TrackID:    d.TrackID,
			Confidence: d.Confidence,
			BBox:       d.BBox,
			ROIOpen:    in.ROIOpen,
			ScopeOpen:  in.ScopeOpen,
			Evidence:   evidence,
			CreatedAt:  now,
		})
	}
	return out
}

func monitorScopeHit(d domain.Detection, deviceID string, hosts, services []string) bool {
	host, _ := d.Evidence["host"].(string)
	if host == "" {
		host = deviceID
	}
	service, _ := d.Evidence["service"].(string)
	return scopeValueAllowed(host, hosts) && scopeValueAllowed(service, services)
}

func scopeValueAllowed(value string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, candidate := range allowed {
		if candidate == "*" || strings.EqualFold(strings.TrimSpace(candidate), value) {
			return true
		}
	}
	return false
}
