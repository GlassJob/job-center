package mysql

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ListTriggersFilter Admin 触点列表过滤。

// jobHasOnlineInstanceSQL 与 ClaimDueTriggers / EarliestPendingFireAt 共用：
// 只有至少一台 ONLINE 且已注册该 Job 的实例时，到期触点才可被认领。
const jobHasOnlineInstanceSQL = `EXISTS (
	SELECT 1 FROM instance_jobs ij
	INNER JOIN instances i ON i.id = ij.instance_id
	WHERE ij.job_id = sch.job_id AND i.status = ?
)`

type ListTriggersFilter struct {
	ScheduleID      string
	JobID           string
	ServiceID       string
	Status          string
	ExecutionStatus string
	FireFrom        *time.Time
	FireTo          *time.Time
	FireHour        *int
	FireMinute      *int
	Page            int
	Limit           int
	ACL             clientacl.Filter
}

// TriggerListRow JOIN 后的触点行。
type TriggerListRow struct {
	model.ScheduleTrigger
	ScheduleCode    string `gorm:"column:schedule_code"`
	ScheduleName    string `gorm:"column:schedule_name"`
	JobCode         string `gorm:"column:job_code"`
	JobName         string `gorm:"column:job_name"`
	ServiceID       string `gorm:"column:service_id"`
	ServiceCode     string `gorm:"column:service_code"`
	ServiceName     string `gorm:"column:service_name"`
	ExecutionStatus string `gorm:"column:execution_status"`
}

func (r TriggerListRow) View() model.ScheduleTriggerView {
	return model.ScheduleTriggerView{
		ID:              r.ID,
		ScheduleID:      r.ScheduleID,
		ScheduleCode:    r.ScheduleCode,
		ScheduleName:    r.ScheduleName,
		JobID:           r.JobID,
		JobCode:         r.JobCode,
		JobName:         r.JobName,
		ServiceID:       r.ServiceID,
		ServiceCode:     r.ServiceCode,
		ServiceName:     r.ServiceName,
		FireAt:          r.FireAt,
		Status:          r.Status,
		ClaimedBy:       r.ClaimedBy,
		ClaimedAt:       r.ClaimedAt,
		ClaimUntil:      r.ClaimUntil,
		ExecutionID:     r.ExecutionID,
		ExecutionStatus: r.ExecutionStatus,
		SkipReason:      r.SkipReason,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}

func (s *Store) listTriggersQuery(ctx context.Context, f ListTriggersFilter) *gorm.DB {
	q := s.db.WithContext(ctx).Table("schedule_triggers AS t").
		Joins("LEFT JOIN schedules AS sch ON sch.id = t.schedule_id").
		Joins("LEFT JOIN jobs AS j ON j.id = t.job_id").
		Joins("LEFT JOIN services AS svc ON svc.id = j.service_id").
		Joins("LEFT JOIN executions AS e ON e.id = t.execution_id")
	if id := strings.TrimSpace(f.ScheduleID); id != "" {
		q = q.Where("t.schedule_id = ?", id)
	}
	if id := strings.TrimSpace(f.JobID); id != "" {
		q = q.Where("t.job_id = ?", id)
	}
	if id := strings.TrimSpace(f.ServiceID); id != "" {
		q = q.Where("j.service_id = ?", id)
	}
	q = clientacl.ApplyJobScope(q, "j.service_id", "j.code", f.ACL)
	if st := strings.TrimSpace(f.Status); st != "" {
		q = q.Where("t.status = ?", st)
	}
	if clause, args := executionStatusCond(f.ExecutionStatus); clause != "" {
		q = q.Where(clause, args...)
	}
	if f.FireFrom != nil {
		q = q.Where("t.fire_at >= ?", *f.FireFrom)
	}
	if f.FireTo != nil {
		q = q.Where("t.fire_at < ?", *f.FireTo)
	}
	if f.FireHour != nil && f.FireMinute != nil {
		q = q.Where(
			"HOUR(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) = ? AND MINUTE(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) = ?",
			*f.FireHour, *f.FireMinute,
		)
	}
	return q
}

func (s *Store) ListTriggers(ctx context.Context, f ListTriggersFilter) ([]TriggerListRow, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Limit < 1 {
		f.Limit = 20
	}
	if f.Limit > 100 {
		f.Limit = 100
	}
	var total int64
	if err := s.listTriggersQuery(ctx, f).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []TriggerListRow
	err := s.listTriggersQuery(ctx, f).
		Select(`t.*,
			COALESCE(sch.code,'') AS schedule_code, COALESCE(sch.name,'') AS schedule_name,
			COALESCE(j.code,'') AS job_code, COALESCE(j.name,'') AS job_name,
			COALESCE(j.service_id,'') AS service_id,
			COALESCE(svc.code,'') AS service_code, COALESCE(svc.name,'') AS service_name,
			COALESCE(e.status,'') AS execution_status`).
		Order("t.fire_at ASC, t.id ASC").
		Limit(f.Limit).Offset((f.Page - 1) * f.Limit).
		Scan(&list).Error
	if err != nil {
		return nil, 0, err
	}
	if list == nil {
		list = []TriggerListRow{}
	}
	return list, total, nil
}

// ListEnabledSchedulesWithCron 返回仍会自动排期的调度：调度启用且有 cron，所属任务启用，所属服务未停用。
func (s *Store) ListEnabledSchedulesWithCron(ctx context.Context) ([]model.Schedule, error) {
	var list []model.Schedule
	err := s.runnableScheduleQuery(ctx).Find(&list).Error
	return list, err
}

func (s *Store) runnableScheduleQuery(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Model(&model.Schedule{}).
		Select("schedules.*").
		Joins("INNER JOIN jobs AS j ON j.id = schedules.job_id").
		Joins("INNER JOIN services AS svc ON svc.id = j.service_id").
		Where("schedules.enabled = ?", true).
		Where("schedules.cron_expression IS NOT NULL AND schedules.cron_expression <> ?", "").
		Where("j.status = ? AND j.enabled = ?", model.JobStatusActive, true).
		Where("svc.status = ?", model.ServiceStatusActive)
}

func (s *Store) ListResumableSchedulesByService(ctx context.Context, serviceID string) ([]model.Schedule, error) {
	var list []model.Schedule
	err := s.runnableScheduleQuery(ctx).Where("j.service_id = ?", serviceID).Find(&list).Error
	return list, err
}

func (s *Store) ListResumableSchedulesByJob(ctx context.Context, jobID string) ([]model.Schedule, error) {
	var list []model.Schedule
	err := s.runnableScheduleQuery(ctx).Where("schedules.job_id = ?", jobID).Find(&list).Error
	return list, err
}

// DeleteFuturePendingForService 删除该服务下尚未到期的 PENDING 触点。
func (s *Store) DeleteFuturePendingForService(ctx context.Context, serviceID string, after time.Time) error {
	return s.db.WithContext(ctx).Exec(`
		DELETE st FROM schedule_triggers AS st
		INNER JOIN jobs AS j ON j.id = st.job_id
		WHERE j.service_id = ? AND st.fire_at >= ? AND st.status = ?
	`, serviceID, after, model.TriggerPending).Error
}

// DeleteFuturePendingForJob 删除该任务下尚未到期的 PENDING 触点。
func (s *Store) DeleteFuturePendingForJob(ctx context.Context, jobID string, after time.Time) error {
	return s.db.WithContext(ctx).Exec(`
		DELETE FROM schedule_triggers
		WHERE job_id = ? AND fire_at >= ? AND status = ?
	`, jobID, after, model.TriggerPending).Error
}

// ClearScheduleFireCacheForService 清掉该服务下调度的生成水位和下次触发缓存。
func (s *Store) ClearScheduleFireCacheForService(ctx context.Context, serviceID string) error {
	return s.db.WithContext(ctx).Exec(`
		UPDATE schedules AS sch
		INNER JOIN jobs AS j ON j.id = sch.job_id
		SET sch.horizon_at = NULL, sch.next_fire_at = NULL
		WHERE j.service_id = ?
	`, serviceID).Error
}

// ClearScheduleFireCacheForJob 清掉该任务下调度的生成水位和下次触发缓存。
func (s *Store) ClearScheduleFireCacheForJob(ctx context.Context, jobID string) error {
	return s.db.WithContext(ctx).Exec(`
		UPDATE schedules
		SET horizon_at = NULL, next_fire_at = NULL
		WHERE job_id = ?
	`, jobID).Error
}

func (s *Store) GetScheduleByID(ctx context.Context, id string) (*model.Schedule, error) {
	var sch model.Schedule
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&sch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sch, nil
}

func (s *Store) UpdateScheduleHorizon(ctx context.Context, id string, horizonAt time.Time, nextFireAt *time.Time) error {
	fields := map[string]any{"horizon_at": horizonAt}
	if nextFireAt != nil {
		fields["next_fire_at"] = *nextFireAt
	}
	return s.db.WithContext(ctx).Model(&model.Schedule{}).Where("id = ?", id).Updates(fields).Error
}

func (s *Store) TouchScheduleLastFire(ctx context.Context, id string, lastFireAt time.Time, nextFireAt *time.Time) error {
	fields := map[string]any{"last_fire_at": lastFireAt}
	if nextFireAt != nil {
		fields["next_fire_at"] = *nextFireAt
	}
	return s.db.WithContext(ctx).Model(&model.Schedule{}).Where("id = ?", id).Updates(fields).Error
}

func (s *Store) ClearScheduleHorizon(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Model(&model.Schedule{}).
		Where("id = ?", id).
		Updates(map[string]any{"horizon_at": nil}).Error
}

func (s *Store) InsertTriggersIgnore(ctx context.Context, triggers []model.ScheduleTrigger) error {
	if len(triggers) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		CreateInBatches(&triggers, 100).Error
}

// NextPendingFireAt 返回 after 之后最早的 PENDING 触点（用作 next_fire_at 缓存）。
// 已逾期未认领的触点不计入，避免「下次触发」卡在过去；逾期用独立 EXISTS 统计。
func (s *Store) NextPendingFireAt(ctx context.Context, scheduleID string, after time.Time) (*time.Time, error) {
	var t model.ScheduleTrigger
	err := s.db.WithContext(ctx).
		Where("schedule_id = ? AND status = ? AND fire_at >= ?", scheduleID, model.TriggerPending, after).
		Order("fire_at ASC").
		Limit(1).
		Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t.FireAt, nil
}

// EarliestPendingFireAt 全局最早「当前可派发」的 PENDING 触点（对应 Job 至少有一台 ONLINE 实例）；无则 nil。
func (s *Store) EarliestPendingFireAt(ctx context.Context) (*time.Time, error) {
	var t model.ScheduleTrigger
	err := s.db.WithContext(ctx).
		Table("schedule_triggers AS st").
		Select("st.*").
		Joins("INNER JOIN schedules AS sch ON sch.id = st.schedule_id").
		Where("st.status = ?", model.TriggerPending).
		Where(jobHasOnlineInstanceSQL, model.InstanceStatusOnline).
		Order("st.fire_at ASC").
		Limit(1).
		Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t.FireAt, nil
}

// ClaimDueTriggers 用 SKIP LOCKED 领取到期 PENDING triggers。
func (s *Store) ClaimDueTriggers(ctx context.Context, nodeID string, now time.Time, limit int, claimTTL time.Duration) ([]model.ScheduleTrigger, error) {
	if limit < 1 {
		limit = 50
	}
	if claimTTL <= 0 {
		claimTTL = 30 * time.Second
	}
	var claimed []model.ScheduleTrigger
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []model.ScheduleTrigger
		err := tx.Table("schedule_triggers AS st").
			Select("st.*").
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Joins("INNER JOIN schedules AS sch ON sch.id = st.schedule_id").
			Where("st.status = ? AND st.fire_at <= ?", model.TriggerPending, now).
			Where(jobHasOnlineInstanceSQL, model.InstanceStatusOnline).
			Order("st.fire_at ASC").
			Limit(limit).
			Find(&rows).Error
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		ids := make([]string, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		until := now.Add(claimTTL)
		if err := tx.Model(&model.ScheduleTrigger{}).
			Where("id IN ? AND status = ?", ids, model.TriggerPending).
			Updates(map[string]any{
				"status":      model.TriggerClaimed,
				"claimed_by":  nodeID,
				"claimed_at":  now,
				"claim_until": until,
			}).Error; err != nil {
			return err
		}
		return tx.Where("id IN ?", ids).Find(&claimed).Error
	})
	return claimed, err
}

func (s *Store) MarkTriggerFired(ctx context.Context, id, executionID string) error {
	return s.db.WithContext(ctx).Model(&model.ScheduleTrigger{}).
		Where("id = ? AND status = ?", id, model.TriggerClaimed).
		Updates(map[string]any{
			"status":       model.TriggerFired,
			"execution_id": executionID,
		}).Error
}

func (s *Store) MarkTriggerSkipped(ctx context.Context, id, reason string) error {
	return s.db.WithContext(ctx).Model(&model.ScheduleTrigger{}).
		Where("id = ? AND status IN ?", id, []string{model.TriggerClaimed, model.TriggerPending}).
		Updates(map[string]any{
			"status":      model.TriggerSkipped,
			"skip_reason": reason,
		}).Error
}

func (s *Store) ReleaseClaimedTrigger(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Model(&model.ScheduleTrigger{}).
		Where("id = ? AND status = ?", id, model.TriggerClaimed).
		Updates(map[string]any{
			"status":      model.TriggerPending,
			"claimed_by":  nil,
			"claimed_at":  nil,
			"claim_until": nil,
		}).Error
}

// DeleteFuturePendingTriggers 删除 fire_at > after 的 PENDING，供重生「先删再插」。
// 同时删掉同窗口 CLAIMED / CANCELLED，避免占住 uk_schedule_fire 导致插不进去。
func (s *Store) DeleteFuturePendingTriggers(ctx context.Context, scheduleID string, after time.Time) (int64, error) {
	res := s.db.WithContext(ctx).
		Where("schedule_id = ? AND fire_at >= ? AND status IN ?",
			scheduleID,
			after,
			[]string{model.TriggerPending, model.TriggerClaimed, model.TriggerCancelled},
		).
		Delete(&model.ScheduleTrigger{})
	return res.RowsAffected, res.Error
}

// CancelFutureTriggers 保留给需要软作废的场景；排班重生请用 DeleteFuturePendingTriggers。
func (s *Store) CancelFutureTriggers(ctx context.Context, scheduleID string, now time.Time, reason string) (int64, error) {
	res := s.db.WithContext(ctx).Model(&model.ScheduleTrigger{}).
		Where("schedule_id = ? AND status IN ? AND fire_at > ?",
			scheduleID,
			[]string{model.TriggerPending, model.TriggerClaimed},
			now,
		).
		Updates(map[string]any{
			"status":      model.TriggerCancelled,
			"skip_reason": reason,
		})
	return res.RowsAffected, res.Error
}

func (s *Store) CancelAllOpenTriggers(ctx context.Context, scheduleID, reason string) (int64, error) {
	res := s.db.WithContext(ctx).Model(&model.ScheduleTrigger{}).
		Where("schedule_id = ? AND status IN ?",
			scheduleID,
			[]string{model.TriggerPending, model.TriggerClaimed},
		).
		Updates(map[string]any{
			"status":      model.TriggerCancelled,
			"skip_reason": reason,
		})
	return res.RowsAffected, res.Error
}

// TriggerDayAgg 按上海自然日分桶的触点统计。
type TriggerDayAgg struct {
	Date      string
	Total     int64
	Pending   int64
	Claimed   int64
	Fired     int64
	Skipped   int64
	Cancelled int64
}

// TriggerExecutionDayAgg 按上海自然日、再按对应执行状态分桶。
type TriggerExecutionDayAgg struct {
	Date   string
	Total  int64
	Counts map[string]int64
}

// TriggerStats 触点聚合统计。
type TriggerStats struct {
	Days              []TriggerDayAgg
	ByStatus          map[string]int64
	ExecutionDays     []TriggerExecutionDayAgg
	ByExecutionStatus map[string]int64
	HeatGrain         string
	HeatDays          []string
	Heatmap           []model.HeatCell
}

// TriggerStatsFilter 触点统计与列表共用的筛选范围。
type TriggerStatsFilter struct {
	ServiceID       string
	JobID           string
	ScheduleID      string
	Status          string
	ExecutionStatus string
	FireHour        *int
	FireMinute      *int
	ACL             clientacl.Filter
}

// executionStatusCond 把执行状态筛选写成 SQL。
// NONE 只匹配没有执行记录的触点，不会命中 FAILED 或其他真实状态。
func executionStatusCond(status string) (string, []any) {
	switch strings.TrimSpace(status) {
	case "":
		return "", nil
	case model.TriggerNoExecution:
		return "(e.id IS NULL OR COALESCE(e.status, '') = '')", nil
	default:
		return "e.status = ?", []any{strings.TrimSpace(status)}
	}
}

func appendTriggerStatsFilters(q string, args []any, f TriggerStatsFilter) (string, []any) {
	if id := strings.TrimSpace(f.ScheduleID); id != "" {
		q += ` AND t.schedule_id = ?`
		args = append(args, id)
	}
	if id := strings.TrimSpace(f.JobID); id != "" {
		q += ` AND t.job_id = ?`
		args = append(args, id)
	}
	if id := strings.TrimSpace(f.ServiceID); id != "" {
		q += ` AND j.service_id = ?`
		args = append(args, id)
	}
	if st := strings.TrimSpace(f.Status); st != "" {
		q += ` AND t.status = ?`
		args = append(args, st)
	}
	if clause, clauseArgs := executionStatusCond(f.ExecutionStatus); clause != "" {
		q += ` AND ` + clause
		args = append(args, clauseArgs...)
	}
	if f.FireHour != nil && f.FireMinute != nil {
		q += ` AND HOUR(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) = ? AND MINUTE(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) = ?`
		args = append(args, *f.FireHour, *f.FireMinute)
	}
	if frag, fragArgs := clientacl.JobScopeSQL("j.service_id", "j.code", f.ACL); frag != "" {
		q += ` AND ` + frag
		args = append(args, fragArgs...)
	}
	return q, args
}

func eachShanghaiDay(start, end time.Time, fn func(key string)) {
	loc := shanghaiLocation()
	startLocal := start.In(loc)
	endLocal := end.In(loc)
	dayCursor := time.Date(startLocal.Year(), startLocal.Month(), startLocal.Day(), 0, 0, 0, 0, loc)
	lastDay := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(), 0, 0, 0, 0, loc)
	if !endLocal.After(lastDay) && endLocal.Equal(lastDay) {
		lastDay = lastDay.AddDate(0, 0, -1)
	}
	for !dayCursor.After(lastDay) {
		fn(dayCursor.Format("2006-01-02"))
		dayCursor = dayCursor.AddDate(0, 0, 1)
	}
}

func (s *Store) GetTriggerStats(ctx context.Context, from, to time.Time, f TriggerStatsFilter) (*TriggerStats, error) {
	start, end := OverviewRange(&from, &to)

	type dayAgg struct {
		Day       string `gorm:"column:day"`
		Total     int64  `gorm:"column:total"`
		Pending   int64  `gorm:"column:pending"`
		Claimed   int64  `gorm:"column:claimed"`
		Fired     int64  `gorm:"column:fired"`
		Skipped   int64  `gorm:"column:skipped"`
		Cancelled int64  `gorm:"column:cancelled"`
	}
	q := `
		SELECT DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d') AS day,
			COUNT(*) AS total,
			CAST(COALESCE(SUM(t.status = ?), 0) AS SIGNED) AS pending,
			CAST(COALESCE(SUM(t.status = ?), 0) AS SIGNED) AS claimed,
			CAST(COALESCE(SUM(t.status = ?), 0) AS SIGNED) AS fired,
			CAST(COALESCE(SUM(t.status = ?), 0) AS SIGNED) AS skipped,
			CAST(COALESCE(SUM(t.status = ?), 0) AS SIGNED) AS cancelled
		FROM schedule_triggers AS t
		LEFT JOIN jobs AS j ON j.id = t.job_id
		LEFT JOIN executions AS e ON e.id = t.execution_id
		WHERE t.fire_at >= ? AND t.fire_at < ?`
	args := []any{
		model.TriggerPending,
		model.TriggerClaimed,
		model.TriggerFired,
		model.TriggerSkipped,
		model.TriggerCancelled,
		start, end,
	}
	q, args = appendTriggerStatsFilters(q, args, f)
	q += ` GROUP BY DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d')`

	var aggs []dayAgg
	if err := s.db.WithContext(ctx).Raw(q, args...).Scan(&aggs).Error; err != nil {
		return nil, err
	}
	byDay := map[string]dayAgg{}
	for _, row := range aggs {
		byDay[row.Day] = row
	}

	days := make([]TriggerDayAgg, 0)
	eachShanghaiDay(start, end, func(key string) {
		row := byDay[key]
		days = append(days, TriggerDayAgg{
			Date: key, Total: row.Total, Pending: row.Pending, Claimed: row.Claimed,
			Fired: row.Fired, Skipped: row.Skipped, Cancelled: row.Cancelled,
		})
	})

	execStatusExpr := `CASE WHEN e.id IS NULL OR COALESCE(e.status, '') = '' THEN ? ELSE e.status END`
	execQ := `
		SELECT DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d') AS day,
			` + execStatusExpr + ` AS exec_status,
			COUNT(*) AS cnt
		FROM schedule_triggers AS t
		LEFT JOIN jobs AS j ON j.id = t.job_id
		LEFT JOIN executions AS e ON e.id = t.execution_id
		WHERE t.fire_at >= ? AND t.fire_at < ?`
	execArgs := []any{model.TriggerNoExecution, start, end}
	execQ, execArgs = appendTriggerStatsFilters(execQ, execArgs, f)
	execQ += ` GROUP BY DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d'), ` + execStatusExpr
	execArgs = append(execArgs, model.TriggerNoExecution)

	type execAgg struct {
		Day    string `gorm:"column:day"`
		Status string `gorm:"column:exec_status"`
		Cnt    int64  `gorm:"column:cnt"`
	}
	var execRows []execAgg
	if err := s.db.WithContext(ctx).Raw(execQ, execArgs...).Scan(&execRows).Error; err != nil {
		return nil, err
	}
	type dayExec struct {
		counts map[string]int64
		total  int64
	}
	byDayExec := map[string]*dayExec{}
	byExecution := map[string]int64{}
	for _, row := range execRows {
		st := row.Status
		if st == "" {
			st = model.TriggerNoExecution
		}
		bucket := byDayExec[row.Day]
		if bucket == nil {
			bucket = &dayExec{counts: map[string]int64{}}
			byDayExec[row.Day] = bucket
		}
		bucket.counts[st] += row.Cnt
		bucket.total += row.Cnt
		byExecution[st] += row.Cnt
	}
	execDays := make([]TriggerExecutionDayAgg, 0)
	eachShanghaiDay(start, end, func(key string) {
		counts := map[string]int64{}
		var total int64
		if bucket := byDayExec[key]; bucket != nil {
			for k, v := range bucket.counts {
				counts[k] = v
			}
			total = bucket.total
		}
		execDays = append(execDays, TriggerExecutionDayAgg{Date: key, Total: total, Counts: counts})
	})

	statusQ := s.db.WithContext(ctx).Table("schedule_triggers AS t").
		Select("t.status AS status, COUNT(*) AS cnt").
		Joins("LEFT JOIN jobs AS j ON j.id = t.job_id").
		Joins("LEFT JOIN executions AS e ON e.id = t.execution_id").
		Where("t.fire_at >= ? AND t.fire_at < ?", start, end)
	if id := strings.TrimSpace(f.ScheduleID); id != "" {
		statusQ = statusQ.Where("t.schedule_id = ?", id)
	}
	if id := strings.TrimSpace(f.JobID); id != "" {
		statusQ = statusQ.Where("t.job_id = ?", id)
	}
	if id := strings.TrimSpace(f.ServiceID); id != "" {
		statusQ = statusQ.Where("j.service_id = ?", id)
	}
	if st := strings.TrimSpace(f.Status); st != "" {
		statusQ = statusQ.Where("t.status = ?", st)
	}
	if clause, clauseArgs := executionStatusCond(f.ExecutionStatus); clause != "" {
		statusQ = statusQ.Where(clause, clauseArgs...)
	}
	statusQ = clientacl.ApplyJobScope(statusQ, "j.service_id", "j.code", f.ACL)
	type statusCount struct {
		Status string `gorm:"column:status"`
		Cnt    int64  `gorm:"column:cnt"`
	}
	var rows []statusCount
	if err := statusQ.Group("t.status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	byStatus := map[string]int64{}
	for _, r := range rows {
		byStatus[r.Status] = r.Cnt
	}
	heatGrain, heatDays, heatmap, err := s.aggregateTriggerHeat(ctx, start, end, f)
	if err != nil {
		return nil, err
	}
	return &TriggerStats{
		Days:              days,
		ByStatus:          byStatus,
		ExecutionDays:     execDays,
		ByExecutionStatus: byExecution,
		HeatGrain:         heatGrain,
		HeatDays:          heatDays,
		Heatmap:           heatmap,
	}, nil
}

func (s *Store) aggregateTriggerHeat(ctx context.Context, from, to time.Time, f TriggerStatsFilter) (string, []string, []model.HeatCell, error) {
	byMinute := heatByMinute(from, to)
	selectMinute := ""
	groupMinute := ""
	if byMinute {
		selectMinute = ", MINUTE(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) AS minute"
		groupMinute = ", MINUTE(DATE_ADD(t.fire_at, INTERVAL 8 HOUR))"
	}
	q := `
		SELECT DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d') AS day,
			HOUR(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) AS hour` + selectMinute + `,
			COUNT(*) AS cnt
		FROM schedule_triggers AS t
		LEFT JOIN jobs AS j ON j.id = t.job_id
		LEFT JOIN executions AS e ON e.id = t.execution_id
		WHERE t.fire_at >= ? AND t.fire_at < ?`
	args := []any{from, to}
	q, args = appendTriggerStatsFilters(q, args, f)
	q += ` GROUP BY DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d'), HOUR(DATE_ADD(t.fire_at, INTERVAL 8 HOUR))` + groupMinute
	return scanHeat(s, ctx, q, args, from, to, byMinute)
}
