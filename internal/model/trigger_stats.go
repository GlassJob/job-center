package model

// TriggerStatsView Admin 触点聚合统计。
type TriggerStatsView struct {
	Days     []TriggerStatsDay `json:"days"`
	ByStatus map[string]int64  `json:"by_status"`
}

// TriggerStatsDay 按 fire_at 的上海自然日分桶。
type TriggerStatsDay struct {
	Date      string `json:"date"`
	Total     int64  `json:"total"`
	Pending   int64  `json:"pending"`
	Claimed   int64  `json:"claimed"`
	Fired     int64  `json:"fired"`
	Skipped   int64  `json:"skipped"`
	Cancelled int64  `json:"cancelled"`
}
