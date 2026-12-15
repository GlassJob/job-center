package model

// JobStatsView 任务列表同口径的聚合统计。
// 在数据库内完成，不返回任务明细。
type JobStatsView struct {
	ByStatus              map[string]int64    `json:"by_status"`
	ByLastExecutionStatus map[string]int64    `json:"by_last_execution_status"`
	Days                  []ExecutionStatsDay `json:"days"`
}
