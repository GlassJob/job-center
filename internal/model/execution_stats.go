package model

// ExecutionStatsView Admin 执行聚合统计。
type ExecutionStatsView struct {
	Days     []ExecutionStatsDay `json:"days"`
	ByStatus map[string]int64    `json:"by_status"`
}

// ExecutionStatsDay 上海自然日分桶。
type ExecutionStatsDay struct {
	Date     string `json:"date"`
	Total    int64  `json:"total"`
	Success  int64  `json:"success"`
	Failed   int64  `json:"failed"`
	Canceled int64  `json:"canceled"`
	Running  int64  `json:"running"`
}
