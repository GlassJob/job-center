package model

// TriggerStatsView Admin 触点聚合统计。
type TriggerStatsView struct {
	Days              []TriggerStatsDay     `json:"days"`
	ByStatus          map[string]int64      `json:"by_status"`
	ExecutionDays     []TriggerExecutionDay `json:"execution_days"`
	ByExecutionStatus map[string]int64      `json:"by_execution_status"`
	// HeatGrain minute（范围不超过 7 天）或 hour。
	HeatGrain string     `json:"heat_grain"`
	HeatDays  []string   `json:"heat_days"`
	Heatmap   []HeatCell `json:"heatmap"`
}

// TriggerExecutionDay 按 fire_at 的上海自然日、再按对应执行状态分桶。
// Counts 的键是执行状态；无对应执行时键为 NONE。
type TriggerExecutionDay struct {
	Date   string           `json:"date"`
	Total  int64            `json:"total"`
	Counts map[string]int64 `json:"counts"`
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
