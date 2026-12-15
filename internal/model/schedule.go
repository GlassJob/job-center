package model

import "time"

const (
	ScheduleConfigSourceDefault = "DEFAULT"
	ScheduleConfigSourceAdmin   = "ADMIN"

	ConcurrencyAllow  = "ALLOW"
	ConcurrencyForbid = "FORBID"
	ConcurrencyQueue  = "QUEUE"

	ConcurrencyScopeJob            = "JOB"
	ConcurrencyScopeSchedule       = "SCHEDULE"
	ConcurrencyScopeIdempotencyKey = "IDEMPOTENCY_KEY"

	MisfireSkip     = "SKIP"
	MisfireFireOnce = "FIRE_ONCE"
	MisfireCatchUp  = "CATCH_UP"

	DispatchLeastLoad  = "LEAST_LOAD"
	DispatchRoundRobin = "ROUND_ROBIN"
	DispatchRandom     = "RANDOM"
)

type Schedule struct {
	ID                      string         `gorm:"column:id;primaryKey"`
	JobID                   string         `gorm:"column:job_id"`
	Code                    string         `gorm:"column:code"`
	Name                    string         `gorm:"column:name"`
	Enabled                 bool           `gorm:"column:enabled"`
	ManualEnabled           bool           `gorm:"column:manual_enabled"`
	CronExpression          string         `gorm:"column:cron_expression"`
	Timezone                string         `gorm:"column:timezone"`
	DefaultParams           map[string]any `gorm:"column:default_params;serializer:json"`
	TimeoutSeconds          uint           `gorm:"column:timeout_seconds"`
	MaxRetries              uint           `gorm:"column:max_retries"`
	RetryBackoff            map[string]any `gorm:"column:retry_backoff;serializer:json"`
	ConcurrencyPolicy       string         `gorm:"column:concurrency_policy"`
	ConcurrencyScope        string         `gorm:"column:concurrency_scope"`
	MaxConcurrency          uint           `gorm:"column:max_concurrency"`
	QueueMax                uint           `gorm:"column:queue_max"`
	MisfirePolicy           string         `gorm:"column:misfire_policy"`
	MisfireThresholdSeconds uint           `gorm:"column:misfire_threshold_seconds"`
	CatchUpMax              uint           `gorm:"column:catch_up_max"`
	DispatchStrategy        string         `gorm:"column:dispatch_strategy"`
	NextFireAt              *time.Time     `gorm:"column:next_fire_at"`
	LastFireAt              *time.Time     `gorm:"column:last_fire_at"`
	HorizonAt               *time.Time     `gorm:"column:horizon_at"`
	ConfigSource            string         `gorm:"column:config_source"`
	Version                 uint           `gorm:"column:version"`
	UpdatedBy               string         `gorm:"column:updated_by"`
	CreatedAt               time.Time      `gorm:"column:created_at"`
	UpdatedAt               time.Time      `gorm:"column:updated_at"`
}

func (Schedule) TableName() string { return "schedules" }

// ScheduleCountItem 分析图的一档计数。
type ScheduleCountItem struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}

// ScheduleHourPoint 未来 24 小时里某一上海时区整点的触点数。At/End 为该柱对应的开火窗口（UTC）。
type ScheduleHourPoint struct {
	At    time.Time `json:"at"`
	End   time.Time `json:"end"`
	Count int64     `json:"count"`
}

// HeatCell 上海时区某一天某个时刻上的计数。
// Minute 为空表示按小时聚合（范围超过 7 天）。
type HeatCell struct {
	Date   string `json:"date"`
	Hour   int    `json:"hour"`
	Minute *int   `json:"minute,omitempty"`
	Count  int64  `json:"count"`
}

// ScheduleHeatCell 调度热力图格子，计数为去重排班数。
type ScheduleHeatCell = HeatCell

// ScheduleStatsView 全局调度分析汇总（配置态 + 已生成触点）。
type ScheduleStatsView struct {
	Total             int64 `json:"total"`
	Enabled           int64 `json:"enabled"`
	Disabled          int64 `json:"disabled"`
	MissingNextFire   int64 `json:"missing_next_fire"`    // 已启用且有 cron，但无 next_fire_at
	NextFireWithin24h int64 `json:"next_fire_within_24h"` // 已启用且 next_fire_at 在未来 24h 内
	// NextFireBuckets 已启用排班的下次触发分桶，互斥：overdue / within_1h / within_24h / later / missing / no_cron。
	NextFireBuckets []ScheduleCountItem `json:"next_fire_buckets"`
	// UpcomingHours 从当前上海时区整点起的 24 个小时，统计待触发触点数。
	UpcomingHours []ScheduleHourPoint `json:"upcoming_hours"`
	// FireGrain 未来图粒度：minute（横轴每天的小时，纵轴分钟，固定 7 天）。
	FireGrain string `json:"fire_grain"`
	// FireHeatDays 未来图横轴覆盖的上海日期，从早到晚。
	FireHeatDays []string `json:"fire_heat_days"`
	// FireHeatmap 未来 7 天待触发触点。只返回 count>0 的格子。
	FireHeatmap []ScheduleHeatCell `json:"fire_heatmap"`
	// HistoryDays 历史热力图实际使用的天数。
	HistoryDays int `json:"history_days"`
	// HistoryGrain minute（不超过 7 天）或 hour（更长范围：横轴日期，纵轴小时）。
	HistoryGrain string `json:"history_grain"`
	// HistoryHeatDays 历史图横轴覆盖的上海日期。
	HistoryHeatDays []string `json:"history_heat_days"`
	// HistoryHeatmap 过去 HistoryDays 内已触发触点。只返回 count>0 的格子。
	HistoryHeatmap []ScheduleHeatCell `json:"history_heatmap"`
}

type ScheduleView struct {
	ID                      string         `json:"id"`
	JobID                   string         `json:"job_id"`
	JobCode                 string         `json:"job_code,omitempty"`
	JobName                 string         `json:"job_name,omitempty"`
	ServiceID               string         `json:"service_id,omitempty"`
	ServiceCode             string         `json:"service_code,omitempty"`
	ServiceName             string         `json:"service_name,omitempty"`
	Code                    string         `json:"code"`
	Name                    string         `json:"name"`
	Enabled                 bool           `json:"enabled"`
	ManualEnabled           bool           `json:"manual_enabled"`
	CronExpression          string         `json:"cron_expression,omitempty"`
	Timezone                string         `json:"timezone"`
	DefaultParams           map[string]any `json:"default_params,omitempty"`
	TimeoutSeconds          uint           `json:"timeout_seconds"`
	MaxRetries              uint           `json:"max_retries"`
	RetryBackoff            map[string]any `json:"retry_backoff"`
	ConcurrencyPolicy       string         `json:"concurrency_policy"`
	ConcurrencyScope        string         `json:"concurrency_scope"`
	MaxConcurrency          uint           `json:"max_concurrency"`
	QueueMax                uint           `json:"queue_max"`
	MisfirePolicy           string         `json:"misfire_policy"`
	MisfireThresholdSeconds uint           `json:"misfire_threshold_seconds"`
	CatchUpMax              uint           `json:"catch_up_max"`
	DispatchStrategy        string         `json:"dispatch_strategy"`
	NextFireAt              *time.Time     `json:"next_fire_at,omitempty"`
	LastFireAt              *time.Time     `json:"last_fire_at,omitempty"`
	HorizonAt               *time.Time     `json:"horizon_at,omitempty"`
	ConfigSource            string         `json:"config_source"`
	Version                 uint           `json:"version"`
	UpdatedBy               string         `json:"updated_by,omitempty"`
	CreatedAt               time.Time      `json:"created_at"`
	UpdatedAt               time.Time      `json:"updated_at"`
}

func (s *Schedule) View() ScheduleView {
	backoff := s.RetryBackoff
	if backoff == nil {
		backoff = map[string]any{"type": "fixed", "interval_seconds": 60}
	}
	return ScheduleView{
		ID:                      s.ID,
		JobID:                   s.JobID,
		Code:                    s.Code,
		Name:                    s.Name,
		Enabled:                 s.Enabled,
		ManualEnabled:           s.ManualEnabled,
		CronExpression:          s.CronExpression,
		Timezone:                s.Timezone,
		DefaultParams:           s.DefaultParams,
		TimeoutSeconds:          s.TimeoutSeconds,
		MaxRetries:              s.MaxRetries,
		RetryBackoff:            backoff,
		ConcurrencyPolicy:       s.ConcurrencyPolicy,
		ConcurrencyScope:        s.ConcurrencyScope,
		MaxConcurrency:          s.MaxConcurrency,
		QueueMax:                s.QueueMax,
		MisfirePolicy:           s.MisfirePolicy,
		MisfireThresholdSeconds: s.MisfireThresholdSeconds,
		CatchUpMax:              s.CatchUpMax,
		DispatchStrategy:        s.DispatchStrategy,
		NextFireAt:              s.NextFireAt,
		LastFireAt:              s.LastFireAt,
		HorizonAt:               s.HorizonAt,
		ConfigSource:            s.ConfigSource,
		Version:                 s.Version,
		UpdatedBy:               s.UpdatedBy,
		CreatedAt:               s.CreatedAt,
		UpdatedAt:               s.UpdatedAt,
	}
}
