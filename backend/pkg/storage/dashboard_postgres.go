package storage

import (
	"context"
	"time"
)

// DashboardLabelCount 数据看板：按告警标签聚合的计数。
type DashboardLabelCount struct {
	Label string  `json:"label"`
	Count int     `json:"count"`
	Ratio float64 `json:"ratio"`
}

// AlarmLabelDistribution 统计 since 之后 alarm_records 按 label 的分布，并返回窗口内总数与全表总数。
func (s *PostgresStore) AlarmLabelDistribution(ctx context.Context, since time.Time) ([]DashboardLabelCount, int, int, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT COALESCE(NULLIF(label,''),'未标注') AS l, count(*) FROM alarm_records WHERE created_at >= $1 GROUP BY 1 ORDER BY 2 DESC, 1", since)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	out := []DashboardLabelCount{}
	total := 0
	for rows.Next() {
		var c DashboardLabelCount
		if err := rows.Scan(&c.Label, &c.Count); err != nil {
			return nil, 0, 0, err
		}
		total += c.Count
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}
	for i := range out {
		if total > 0 {
			out[i].Ratio = float64(out[i].Count) / float64(total)
		}
	}
	var all int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM alarm_records").Scan(&all); err != nil {
		return nil, 0, 0, err
	}
	return out, total, all, nil
}
