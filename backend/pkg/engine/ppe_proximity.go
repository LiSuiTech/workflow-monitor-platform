package engine

import (
	"math"
	"strings"

	"workflow-monitor-platform/pkg/domain"
)

// personRegionBox 在没有姿态/头部检测框时，用人员框的相对区域近似匹配区。
// matchRegion: head=顶部区域，torso=躯干带，full=整框。
func personRegionBox(person domain.BBox, matchRegion string, topRatio, y0, y1 float64) domain.BBox {
	region := strings.ToLower(strings.TrimSpace(matchRegion))
	if region == "" {
		region = "head"
	}
	if topRatio <= 0 || topRatio > 1 {
		topRatio = 0.35
	}
	if y0 < 0 || y0 >= 1 {
		y0 = 0.25
	}
	if y1 <= y0 || y1 > 1 {
		y1 = 0.85
	}
	switch region {
	case "torso":
		yy0 := person.Y + person.Height*y0
		yy1 := person.Y + person.Height*y1
		return domain.BBox{X: person.X, Y: yy0, Width: person.Width, Height: math.Max(0, yy1-yy0)}
	case "full":
		return person
	default: // head
		return domain.BBox{X: person.X, Y: person.Y, Width: person.Width, Height: person.Height * topRatio}
	}
}

func boxCenter(b domain.BBox) (float64, float64) {
	return b.X + b.Width/2, b.Y + b.Height/2
}

func pointInBox(x, y float64, b domain.BBox) bool {
	return x >= b.X && y >= b.Y && x <= b.X+b.Width && y <= b.Y+b.Height
}

// itemOverlapRatio 物品框与匹配区的交集面积 / 物品框面积。
func itemOverlapRatio(item, region domain.BBox) float64 {
	area := item.Width * item.Height
	if area <= 0 {
		return 0
	}
	x1 := math.Max(item.X, region.X)
	y1 := math.Max(item.Y, region.Y)
	x2 := math.Min(item.X+item.Width, region.X+region.Width)
	y2 := math.Min(item.Y+item.Height, region.Y+region.Height)
	inter := math.Max(0, x2-x1) * math.Max(0, y2-y1)
	return inter / area
}

func itemMatchesRegion(item, region domain.BBox, minOverlap float64) bool {
	if minOverlap <= 0 {
		minOverlap = 0.3
	}
	cx, cy := boxCenter(item)
	if pointInBox(cx, cy, region) {
		return true
	}
	return itemOverlapRatio(item, region) >= minOverlap
}

// bboxGapDistance 归一化坐标系下两框最近点间距；相交则为 0。
func bboxGapDistance(a, b domain.BBox) float64 {
	ax2, ay2 := a.X+a.Width, a.Y+a.Height
	bx2, by2 := b.X+b.Width, b.Y+b.Height
	dx := 0.0
	if ax2 < b.X {
		dx = b.X - ax2
	} else if bx2 < a.X {
		dx = a.X - bx2
	}
	dy := 0.0
	if ay2 < b.Y {
		dy = b.Y - ay2
	} else if by2 < a.Y {
		dy = a.Y - by2
	}
	if dx == 0 && dy == 0 {
		return 0
	}
	return math.Hypot(dx, dy)
}

func centerNormalizedDistance(a, b domain.BBox) float64 {
	ax, ay := boxCenter(a)
	bx, by := boxCenter(b)
	return math.Hypot(ax-bx, ay-by)
}

func filterPPEWear(dets []domain.Detection, params domain.ConditionFilterParams) []domain.Detection {
	personLabel := strings.TrimSpace(params.PersonLabel)
	if personLabel == "" {
		personLabel = "人"
	}
	itemLabel := strings.TrimSpace(params.ItemLabel)
	if itemLabel == "" {
		itemLabel = "安全帽"
	}
	emitMode := strings.ToLower(strings.TrimSpace(params.EmitMode))
	if emitMode == "" {
		emitMode = "not_worn"
	}
	minOverlap := params.MinItemOverlap
	if minOverlap <= 0 {
		minOverlap = 0.3
	}

	var persons, items []domain.Detection
	for _, d := range dets {
		switch d.Label {
		case personLabel:
			persons = append(persons, d)
		case itemLabel:
			items = append(items, d)
		}
	}

	out := make([]domain.Detection, 0, len(persons))
	for _, p := range persons {
		region := personRegionBox(p.BBox, params.MatchRegion, params.RegionTopRatio, params.RegionY0Ratio, params.RegionY1Ratio)
		worn := false
		for _, it := range items {
			if itemMatchesRegion(it.BBox, region, minOverlap) {
				worn = true
				break
			}
		}
		keep := (emitMode == "worn" && worn) || (emitMode != "worn" && !worn)
		if !keep {
			continue
		}
		d := p
		if lbl := strings.TrimSpace(params.ResultLabel); lbl != "" {
			d.Label = lbl
		}
		if d.Evidence == nil {
			d.Evidence = map[string]any{}
		}
		d.Evidence["ppe_worn"] = worn
		d.Evidence["ppe_match_region"] = strings.TrimSpace(params.MatchRegion)
		if d.Evidence["ppe_match_region"] == "" {
			d.Evidence["ppe_match_region"] = "head"
		}
		d.Evidence["ppe_match_basis"] = "人员框相对区域（无姿态/头部模型时用人框上部或躯干带近似）"
		d.Evidence["ppe_item_label"] = itemLabel
		if s := strings.TrimSpace(params.SeverityHint); s != "" {
			d.Evidence["severity"] = s
		}
		out = append(out, d)
	}
	return out
}

func filterProximity(dets []domain.Detection, params domain.ConditionFilterParams) []domain.Detection {
	la := strings.TrimSpace(params.LabelA)
	lb := strings.TrimSpace(params.LabelB)
	if la == "" {
		la = "人"
	}
	if lb == "" {
		lb = "挖掘机"
	}
	mode := strings.ToLower(strings.TrimSpace(params.DistanceMode))
	if mode == "" {
		mode = "bbox_gap"
	}
	maxDist := params.MaxDistance
	if maxDist <= 0 {
		maxDist = 0.05
	}
	matched := map[int]bool{}
	metaPairs := 0
	for i := 0; i < len(dets); i++ {
		for j := i + 1; j < len(dets); j++ {
			di, dj := dets[i], dets[j]
			pairOK := (di.Label == la && dj.Label == lb) || (di.Label == lb && dj.Label == la)
			if !pairOK {
				continue
			}
			var dist float64
			switch mode {
			case "center_normalized":
				dist = centerNormalizedDistance(di.BBox, dj.BBox)
			default:
				dist = bboxGapDistance(di.BBox, dj.BBox)
			}
			if dist <= maxDist {
				matched[i] = true
				matched[j] = true
				metaPairs++
			}
		}
	}
	out := make([]domain.Detection, 0, len(matched))
	for i, d := range dets {
		if !matched[i] {
			continue
		}
		nd := d
		if nd.Evidence == nil {
			nd.Evidence = map[string]any{}
		}
		nd.Evidence["proximity_hit"] = true
		nd.Evidence["proximity_distance_mode"] = mode
		nd.Evidence["proximity_max_distance"] = maxDist
		nd.Evidence["proximity_distance_basis"] = map[string]string{
			"bbox_gap":           "归一化坐标下两框最近点间距，相交为 0",
			"center_normalized":  "归一化坐标下两框中心点欧氏距离",
		}[mode]
		if s := strings.TrimSpace(params.SeverityHint); s != "" {
			nd.Evidence["severity"] = s
		}
		out = append(out, nd)
	}
	_ = metaPairs
	return out
}
