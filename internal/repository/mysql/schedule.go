package mysql

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
	"gorm.io/gorm"
)

func (s *Store) CreateSchedule(ctx context.Context, sch *model.Schedule) error {
	if sch.RetryBackoff == nil {
		sch.RetryBackoff = map[string]any{"type": "fixed", "interval_seconds": 60}
	}
	if sch.Timezone == "" {
		sch.Timezone = "UTC"
	}
	if sch.ConcurrencyPolicy == "" {
		sch.ConcurrencyPolicy = model.ConcurrencyForbid
	}
	if sch.ConcurrencyScope == "" {
		sch.ConcurrencyScope = model.ConcurrencyScopeJob
	}
	if sch.MaxConcurrency == 0 {
		sch.MaxConcurrency = 1
	}
	if sch.QueueMax == 0 {
		sch.QueueMax = 10
	}
	if sch.MisfirePolicy == "" {
		sch.MisfirePolicy = model.MisfireSkip
	}
	if sch.MisfireThresholdSeconds == 0 {
		sch.MisfireThresholdSeconds = 60
	}
	if sch.CatchUpMax == 0 {
		sch.CatchUpMax = 10
	}
	if sch.DispatchStrategy == "" {
		sch.DispatchStrategy = model.DispatchLeastLoad
	}
	if sch.ConfigSource == "" {
		sch.ConfigSource = model.ScheduleConfigSourceAdmin
	}
	err := s.db.WithContext(ctx).Create(sch).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return ErrConflict
	}
	return err
}

func (s *Store) GetSchedule(ctx context.Context, jobID, id string) (*model.Schedule, error) {
	var sch model.Schedule
	err := s.db.WithContext(ctx).Where("id = ? AND job_id = ?", id, jobID).First(&sch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sch, nil
}

func (s *Store) GetScheduleByJobAndCode(ctx context.Context, jobID, code string) (*model.Schedule, error) {
	var sch model.Schedule
	err := s.db.WithContext(ctx).Where("job_id = ? AND code = ?", jobID, code).First(&sch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sch, nil
}

func (s *Store) ExistsScheduleCode(ctx context.Context, jobID, code, excludeID string) (bool, error) {
	q := s.db.WithContext(ctx).Model(&model.Schedule{}).Where("job_id = ? AND code = ?", jobID, code)
	if excludeID != "" {
		q = q.Where("id <> ?", excludeID)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) ListSchedules(ctx context.Context, jobID, keyword string, enabled *bool, page, limit int) ([]model.Schedule, int64, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	q := s.db.WithContext(ctx).Model(&model.Schedule{}).Where("job_id = ?", jobID)
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := likePat(kw)
		q = q.Where(asUTF8("id")+" LIKE ? OR "+asUTF8("code")+" LIKE ? OR name LIKE ?", like, like, like)
	}
	if enabled != nil {
		q = q.Where("enabled = ?", *enabled)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.Schedule
	err := q.Order("created_at DESC").Limit(limit).Offset((page - 1) * limit).Find(&list).Error
	return list, total, err
}

// ListSchedulesFilter 全局排班列表过滤。
type ListSchedulesFilter struct {
	ServiceID string
	JobID     string
	Keyword   string
	Enabled   *bool
	// Focus：分析筛选。missing_next_fire | next_24h | overdue | later | no_cron；空=不限。
	Focus string
	// FireHour/FireMinute 同时非 nil 时，只保留未来 7 天内、上海时刻为该时分的待触发排班。
	// FireDate 非空时再限定上海日期（YYYY-MM-DD），对应分钟图上的某一格。
	FireDate   string
	FireHour   *int
	FireMinute *int
	Page       int
	Limit      int
	ACL   clientacl.Filter
	Now   time.Time // 时间类 Focus 用；零值则取 time.Now().UTC()
}

// ScheduleListRow JOIN 后的排班行（含 job/service 摘要）。
type ScheduleListRow struct {
	model.Schedule
	JobCode     string `gorm:"column:job_code"`
	JobName     string `gorm:"column:job_name"`
	ServiceID   string `gorm:"column:service_id"`
	ServiceCode string `gorm:"column:service_code"`
	ServiceName string `gorm:"column:service_name"`
}

func (r ScheduleListRow) View() model.ScheduleView {
	v := r.Schedule.View()
	v.JobCode = r.JobCode
	v.JobName = r.JobName
	v.ServiceID = r.ServiceID
	v.ServiceCode = r.ServiceCode
	v.ServiceName = r.ServiceName
	return v
}

func (s *Store) listSchedulesGlobalQuery(ctx context.Context, f ListSchedulesFilter) *gorm.DB {
	q := s.db.WithContext(ctx).Table("schedules AS sch").
		Joins("INNER JOIN jobs AS j ON j.id = sch.job_id").
		Joins("LEFT JOIN services AS svc ON svc.id = j.service_id")
	if id := strings.TrimSpace(f.ServiceID); id != "" {
		q = q.Where("j.service_id = ?", id)
	}
	if id := strings.TrimSpace(f.JobID); id != "" {
		q = q.Where("sch.job_id = ?", id)
	}
	q = clientacl.ApplyJobScope(q, "j.service_id", "j.code", f.ACL)
	if f.Enabled != nil {
		q = q.Where("sch.enabled = ?", *f.Enabled)
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := likePat(kw)
		q = q.Where(
			asUTF8("sch.id")+" LIKE ? OR "+asUTF8("sch.code")+" LIKE ? OR sch.name LIKE ? OR "+
				asUTF8("sch.cron_expression")+" LIKE ? OR "+asUTF8("j.code")+" LIKE ? OR j.name LIKE ?",
			like, like, like, like, like, like,
		)
	}
	switch strings.TrimSpace(f.Focus) {
	case "missing_next_fire":
		now := scheduleFilterNow(f.Now)
		q = q.Where(`sch.enabled = ? AND sch.cron_expression IS NOT NULL AND sch.cron_expression <> '' AND NOT EXISTS (
			SELECT 1 FROM schedule_triggers AS t
			WHERE t.schedule_id = sch.id AND t.status = ? AND t.fire_at >= ?
		)`, true, model.TriggerPending, now)
	case "next_24h":
		now := scheduleFilterNow(f.Now)
		q = q.Where(`sch.enabled = ? AND EXISTS (
			SELECT 1 FROM schedule_triggers AS t
			WHERE t.schedule_id = sch.id AND t.status = ? AND t.fire_at >= ? AND t.fire_at < ?
		)`, true, model.TriggerPending, now, now.Add(24*time.Hour))
	case "overdue":
		now := scheduleFilterNow(f.Now)
		q = q.Where(`sch.enabled = ? AND sch.cron_expression IS NOT NULL AND sch.cron_expression <> '' AND EXISTS (
			SELECT 1 FROM schedule_triggers AS t
			WHERE t.schedule_id = sch.id AND t.status = ? AND t.fire_at < ?
		)`, true, model.TriggerPending, now)
	case "later":
		now := scheduleFilterNow(f.Now)
		q = q.Where(`sch.enabled = ? AND sch.cron_expression IS NOT NULL AND sch.cron_expression <> '' AND EXISTS (
			SELECT 1 FROM schedule_triggers AS t
			WHERE t.schedule_id = sch.id AND t.status = ? AND t.fire_at >= ?
		)`, true, model.TriggerPending, now.Add(24*time.Hour))
	case "no_cron":
		q = q.Where("sch.enabled = ? AND (sch.cron_expression IS NULL OR sch.cron_expression = '')", true)
	}
	if f.FireHour != nil && f.FireMinute != nil {
		now := scheduleFilterNow(f.Now)
		date := strings.TrimSpace(f.FireDate)
		sql := `EXISTS (
			SELECT 1 FROM schedule_triggers AS t
			WHERE t.schedule_id = sch.id
				AND t.status IN (?, ?)
				AND t.fire_at >= ? AND t.fire_at < ?
				AND HOUR(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) = ?
				AND MINUTE(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) = ?`
		args := []any{model.TriggerPending, model.TriggerClaimed, now, now.Add(7 * 24 * time.Hour), *f.FireHour, *f.FireMinute}
		if date != "" {
			sql += ` AND DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d') = ?`
			args = append(args, date)
		}
		q = q.Where(sql+")", args...)
	}
	return q
}

func scheduleFilterNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now().UTC()
	}
	return now
}

// scheduleStatsBaseQuery 分析汇总作用域（服务/任务/ACL），不含 enabled/keyword/focus。
func (s *Store) scheduleStatsBaseQuery(ctx context.Context, serviceID, jobID string, acl clientacl.Filter) *gorm.DB {
	q := s.db.WithContext(ctx).Table("schedules AS sch").
		Joins("INNER JOIN jobs AS j ON j.id = sch.job_id")
	if id := strings.TrimSpace(serviceID); id != "" {
		q = q.Where("j.service_id = ?", id)
	}
	if id := strings.TrimSpace(jobID); id != "" {
		q = q.Where("sch.job_id = ?", id)
	}
	return clientacl.ApplyJobScope(q, "j.service_id", "j.code", acl)
}

func (s *Store) GetScheduleStats(ctx context.Context, serviceID, jobID string, acl clientacl.Filter, now time.Time) (*model.ScheduleStatsView, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	count := func(q *gorm.DB) (int64, error) {
		var n int64
		err := q.Count(&n).Error
		return n, err
	}
	out := &model.ScheduleStatsView{}
	var err error
	if out.Total, err = count(s.scheduleStatsBaseQuery(ctx, serviceID, jobID, acl)); err != nil {
		return nil, err
	}
	if out.Enabled, err = count(s.scheduleStatsBaseQuery(ctx, serviceID, jobID, acl).Where("sch.enabled = ?", true)); err != nil {
		return nil, err
	}
	if out.Disabled, err = count(s.scheduleStatsBaseQuery(ctx, serviceID, jobID, acl).Where("sch.enabled = ?", false)); err != nil {
		return nil, err
	}
	liveNextSQL := `EXISTS (
		SELECT 1 FROM schedule_triggers AS t
		WHERE t.schedule_id = sch.id AND t.status = ? AND t.fire_at >= ?)`
	if out.MissingNextFire, err = count(s.scheduleStatsBaseQuery(ctx, serviceID, jobID, acl).Where(
		"sch.enabled = ? AND sch.cron_expression IS NOT NULL AND sch.cron_expression <> '' AND NOT "+liveNextSQL,
		true, model.TriggerPending, now,
	)); err != nil {
		return nil, err
	}
	if out.NextFireWithin24h, err = count(s.scheduleStatsBaseQuery(ctx, serviceID, jobID, acl).Where(
		`sch.enabled = ? AND EXISTS (
			SELECT 1 FROM schedule_triggers AS t
			WHERE t.schedule_id = sch.id AND t.status = ? AND t.fire_at >= ? AND t.fire_at < ?
		)`,
		true, model.TriggerPending, now, now.Add(24*time.Hour),
	)); err != nil {
		return nil, err
	}
	buckets, err := s.scheduleNextFireBuckets(ctx, serviceID, jobID, acl, now)
	if err != nil {
		return nil, err
	}
	out.NextFireBuckets = buckets
	if out.UpcomingHours, err = s.scheduleUpcomingHours(ctx, serviceID, jobID, acl, now); err != nil {
		return nil, err
	}
	futureEnd := now.Add(7 * 24 * time.Hour)
	out.FireGrain = "minute"
	out.FireHeatDays = shanghaiDays(now, futureEnd)
	if out.FireHeatmap, err = s.scheduleSlotHeatmap(ctx, serviceID, jobID, acl, now, futureEnd, []string{model.TriggerPending, model.TriggerClaimed}, true, true); err != nil {
		return nil, err
	}
	return out, nil
}

// FillHistoryHeatmap 填充过去 historyDays 天内已触发（FIRED）的热力图。
// 不超过 7 天用分钟格；更长只用小时格。
func (s *Store) FillHistoryHeatmap(ctx context.Context, out *model.ScheduleStatsView, serviceID, jobID string, acl clientacl.Filter, now time.Time, historyDays int) error {
	if out == nil {
		return nil
	}
	out.HistoryDays = historyDays
	from := now.Add(-time.Duration(historyDays) * 24 * time.Hour)
	out.HistoryHeatDays = shanghaiDays(from, now)
	minute := historyDays <= 7
	if minute {
		out.HistoryGrain = "minute"
	} else {
		out.HistoryGrain = "hour"
	}
	cells, err := s.scheduleSlotHeatmap(ctx, serviceID, jobID, acl, from, now, []string{model.TriggerFired}, false, minute)
	if err != nil {
		return err
	}
	out.HistoryHeatmap = cells
	return nil
}

func heatByMinute(from, to time.Time) bool {
	return to.Sub(from) <= 7*24*time.Hour
}

func scanHeat(s *Store, ctx context.Context, q string, args []any, from, to time.Time, byMinute bool) (string, []string, []model.HeatCell, error) {
	type row struct {
		Day    string `gorm:"column:day"`
		Hour   int    `gorm:"column:hour"`
		Minute int    `gorm:"column:minute"`
		Cnt    int64  `gorm:"column:cnt"`
	}
	var rows []row
	if err := s.db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
		return "", nil, nil, err
	}
	cells := make([]model.HeatCell, 0, len(rows))
	for _, item := range rows {
		if item.Cnt <= 0 {
			continue
		}
		cell := model.HeatCell{Date: item.Day, Hour: item.Hour, Count: item.Cnt}
		if byMinute {
			minute := item.Minute
			cell.Minute = &minute
		}
		cells = append(cells, cell)
	}
	grain := "hour"
	if byMinute {
		grain = "minute"
	}
	return grain, shanghaiDays(from, to), cells, nil
}

func shanghaiDays(from, to time.Time) []string {
	loc := shanghaiLocation()
	cur := time.Date(from.In(loc).Year(), from.In(loc).Month(), from.In(loc).Day(), 0, 0, 0, 0, loc)
	end := to.In(loc)
	days := make([]string, 0, 8)
	for cur.Before(end) {
		days = append(days, cur.Format("2006-01-02"))
		cur = cur.AddDate(0, 0, 1)
	}
	if len(days) == 0 {
		return []string{from.In(loc).Format("2006-01-02")}
	}
	return days
}

func (s *Store) scheduleNextFireBuckets(ctx context.Context, serviceID, jobID string, acl clientacl.Filter, now time.Time) ([]model.ScheduleCountItem, error) {
	h1 := now.Add(time.Hour)
	h24 := now.Add(24 * time.Hour)
	var agg struct {
		Overdue   int64 `gorm:"column:overdue"`
		Within1h  int64 `gorm:"column:within_1h"`
		Within24h int64 `gorm:"column:within_24h"`
		Later     int64 `gorm:"column:later"`
		Missing   int64 `gorm:"column:missing"`
		NoCron    int64 `gorm:"column:no_cron"`
	}
	hasCron := "sch.cron_expression IS NOT NULL AND sch.cron_expression <> ''"
	err := s.scheduleStatsBaseQuery(ctx, serviceID, jobID, acl).
		Joins(`LEFT JOIN (
			SELECT schedule_id, MIN(fire_at) AS next_fire_at
			FROM schedule_triggers
			WHERE status = ? AND fire_at >= ?
			GROUP BY schedule_id
		) AS nf ON nf.schedule_id = sch.id`, model.TriggerPending, now).
		Joins(`LEFT JOIN (
			SELECT DISTINCT schedule_id
			FROM schedule_triggers
			WHERE status = ? AND fire_at < ?
		) AS od ON od.schedule_id = sch.id`, model.TriggerPending, now).
		Where("sch.enabled = ?", true).
		Select(`
			COALESCE(SUM(CASE WHEN sch.cron_expression IS NULL OR sch.cron_expression = '' THEN 1 ELSE 0 END), 0) AS no_cron,
			COALESCE(SUM(CASE WHEN `+hasCron+` AND nf.next_fire_at IS NULL THEN 1 ELSE 0 END), 0) AS missing,
			COALESCE(SUM(CASE WHEN `+hasCron+` AND od.schedule_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS overdue,
			COALESCE(SUM(CASE WHEN `+hasCron+` AND nf.next_fire_at IS NOT NULL AND nf.next_fire_at < ? THEN 1 ELSE 0 END), 0) AS within_1h,
			COALESCE(SUM(CASE WHEN `+hasCron+` AND nf.next_fire_at IS NOT NULL AND nf.next_fire_at >= ? AND nf.next_fire_at < ? THEN 1 ELSE 0 END), 0) AS within_24h,
			COALESCE(SUM(CASE WHEN `+hasCron+` AND nf.next_fire_at IS NOT NULL AND nf.next_fire_at >= ? THEN 1 ELSE 0 END), 0) AS later
		`, h1, h1, h24, h24).
		Scan(&agg).Error
	if err != nil {
		return nil, err
	}
	return []model.ScheduleCountItem{
		{Key: "overdue", Count: agg.Overdue},
		{Key: "within_1h", Count: agg.Within1h},
		{Key: "within_24h", Count: agg.Within24h},
		{Key: "later", Count: agg.Later},
		{Key: "missing", Count: agg.Missing},
		{Key: "no_cron", Count: agg.NoCron},
	}, nil
}

func (s *Store) scheduleUpcomingHours(ctx context.Context, serviceID, jobID string, acl clientacl.Filter, now time.Time) ([]model.ScheduleHourPoint, error) {
	loc := shanghaiLocation()
	local := now.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, loc)
	end := start.Add(24 * time.Hour)
	type row struct {
		HourKey string `gorm:"column:hour_key"`
		Cnt     int64  `gorm:"column:cnt"`
	}
	q := `
		SELECT DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d %H') AS hour_key,
			COUNT(*) AS cnt
		FROM schedule_triggers AS t
		INNER JOIN schedules AS sch ON sch.id = t.schedule_id
		INNER JOIN jobs AS j ON j.id = t.job_id
		WHERE sch.enabled = 1
			AND t.status IN (?, ?)
			AND t.fire_at >= ? AND t.fire_at < ?`
	args := []any{model.TriggerPending, model.TriggerClaimed, now.UTC(), end.UTC()}
	q, args = appendTriggerStatsScope(q, args, serviceID, jobID, acl)
	q += ` GROUP BY DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d %H')`
	var rows []row
	if err := s.db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	byKey := make(map[string]int64, len(rows))
	for _, item := range rows {
		byKey[item.HourKey] = item.Cnt
	}
	out := make([]model.ScheduleHourPoint, 0, 24)
	for i := 0; i < 24; i++ {
		bucket := start.Add(time.Duration(i) * time.Hour)
		from := bucket.UTC()
		if i == 0 {
			from = now.UTC()
		}
		out = append(out, model.ScheduleHourPoint{
			At:    from,
			End:   bucket.Add(time.Hour).UTC(),
			Count: byKey[bucket.Format("2006-01-02 15")],
		})
	}
	return out, nil
}

func (s *Store) scheduleSlotHeatmap(ctx context.Context, serviceID, jobID string, acl clientacl.Filter, from, to time.Time, statuses []string, enabledOnly, byMinute bool) ([]model.ScheduleHeatCell, error) {
	type row struct {
		Day    string `gorm:"column:day"`
		Hour   int    `gorm:"column:hour"`
		Minute int    `gorm:"column:minute"`
		Cnt    int64  `gorm:"column:cnt"`
	}
	selectMinute := ""
	groupMinute := ""
	if byMinute {
		selectMinute = ", MINUTE(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) AS minute"
		groupMinute = ", MINUTE(DATE_ADD(t.fire_at, INTERVAL 8 HOUR))"
	}
	q := `
		SELECT DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d') AS day,
			HOUR(DATE_ADD(t.fire_at, INTERVAL 8 HOUR)) AS hour` + selectMinute + `,
			COUNT(DISTINCT t.schedule_id) AS cnt
		FROM schedule_triggers AS t
		INNER JOIN schedules AS sch ON sch.id = t.schedule_id
		INNER JOIN jobs AS j ON j.id = t.job_id
		WHERE t.fire_at >= ? AND t.fire_at < ?`
	args := []any{from.UTC(), to.UTC()}
	if enabledOnly {
		q += ` AND sch.enabled = 1`
	}
	if len(statuses) > 0 {
		holders := make([]string, len(statuses))
		for i, st := range statuses {
			holders[i] = "?"
			args = append(args, st)
		}
		q += ` AND t.status IN (` + strings.Join(holders, ",") + `)`
	}
	q, args = appendTriggerStatsScope(q, args, serviceID, jobID, acl)
	q += ` GROUP BY DATE_FORMAT(DATE_ADD(t.fire_at, INTERVAL 8 HOUR), '%Y-%m-%d'), HOUR(DATE_ADD(t.fire_at, INTERVAL 8 HOUR))` + groupMinute
	var rows []row
	if err := s.db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]model.ScheduleHeatCell, 0, len(rows))
	for _, item := range rows {
		if item.Cnt <= 0 {
			continue
		}
		cell := model.ScheduleHeatCell{Date: item.Day, Hour: item.Hour, Count: item.Cnt}
		if byMinute {
			minute := item.Minute
			cell.Minute = &minute
		}
		out = append(out, cell)
	}
	return out, nil
}

func appendTriggerStatsScope(q string, args []any, serviceID, jobID string, acl clientacl.Filter) (string, []any) {
	if id := strings.TrimSpace(jobID); id != "" {
		q += ` AND t.job_id = ?`
		args = append(args, id)
	}
	if id := strings.TrimSpace(serviceID); id != "" {
		q += ` AND j.service_id = ?`
		args = append(args, id)
	}
	if frag, fragArgs := clientacl.JobScopeSQL("j.service_id", "j.code", acl); frag != "" {
		q += ` AND ` + frag
		args = append(args, fragArgs...)
	}
	return q, args
}

func (s *Store) ListSchedulesGlobal(ctx context.Context, f ListSchedulesFilter) ([]ScheduleListRow, int64, error) {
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
	if err := s.listSchedulesGlobalQuery(ctx, f).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []ScheduleListRow
	err := s.listSchedulesGlobalQuery(ctx, f).
		Select(`sch.*,
			COALESCE(j.code,'') AS job_code, COALESCE(j.name,'') AS job_name,
			COALESCE(j.service_id,'') AS service_id,
			COALESCE(svc.code,'') AS service_code, COALESCE(svc.name,'') AS service_name`).
		Order("sch.next_fire_at IS NULL, sch.next_fire_at ASC, sch.id ASC").
		Limit(f.Limit).Offset((f.Page - 1) * f.Limit).
		Scan(&list).Error
	if err != nil {
		return nil, 0, err
	}
	if list == nil {
		list = []ScheduleListRow{}
	}
	if err := s.overlayLiveNextFireAt(ctx, list, scheduleFilterNow(f.Now)); err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// overlayLiveNextFireAt 用「当前之后最早 PENDING」覆盖列表里的 next_fire_at，避免缓存停在已过时刻。
func (s *Store) overlayLiveNextFireAt(ctx context.Context, list []ScheduleListRow, now time.Time) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]string, 0, len(list))
	index := make(map[string][]int, len(list))
	for i := range list {
		id := list[i].ID
		if id == "" {
			continue
		}
		if _, ok := index[id]; !ok {
			ids = append(ids, id)
		}
		index[id] = append(index[id], i)
	}
	if len(ids) == 0 {
		return nil
	}
	type row struct {
		ScheduleID string    `gorm:"column:schedule_id"`
		NextFireAt time.Time `gorm:"column:next_fire_at"`
	}
	var rows []row
	err := s.db.WithContext(ctx).Raw(`
		SELECT schedule_id, MIN(fire_at) AS next_fire_at
		FROM schedule_triggers
		WHERE status = ? AND fire_at >= ? AND schedule_id IN ?
		GROUP BY schedule_id
	`, model.TriggerPending, now.UTC(), ids).Scan(&rows).Error
	if err != nil {
		return err
	}
	for i := range list {
		list[i].NextFireAt = nil
	}
	for _, item := range rows {
		fire := item.NextFireAt.UTC()
		for _, idx := range index[item.ScheduleID] {
			t := fire
			list[idx].NextFireAt = &t
		}
	}
	return nil
}

type SchedulePatch struct {
	Name                    *string
	Enabled                 *bool
	ManualEnabled           *bool
	CronExpression          *string
	ClearCron               bool
	Timezone                *string
	DefaultParams           *map[string]any
	ClearDefaultParams      bool
	TimeoutSeconds          *uint
	MaxRetries              *uint
	RetryBackoff            *map[string]any
	ConcurrencyPolicy       *string
	ConcurrencyScope        *string
	MaxConcurrency          *uint
	QueueMax                *uint
	MisfirePolicy           *string
	MisfireThresholdSeconds *uint
	CatchUpMax              *uint
	DispatchStrategy        *string
	ConfigSource            *string
	UpdatedBy               string
	ExpectedVersion         uint
}

func (s *Store) PatchScheduleCAS(ctx context.Context, jobID, id string, p SchedulePatch) (*model.Schedule, error) {
	updates := map[string]any{
		"updated_by": p.UpdatedBy,
		"version":    gorm.Expr("version + 1"),
	}
	if p.Name != nil {
		updates["name"] = *p.Name
	}
	if p.Enabled != nil {
		updates["enabled"] = *p.Enabled
	}
	if p.ManualEnabled != nil {
		updates["manual_enabled"] = *p.ManualEnabled
	}
	if p.ClearCron {
		updates["cron_expression"] = nil
	} else if p.CronExpression != nil {
		if *p.CronExpression == "" {
			updates["cron_expression"] = nil
		} else {
			updates["cron_expression"] = *p.CronExpression
		}
	}
	if p.Timezone != nil {
		updates["timezone"] = *p.Timezone
	}
	if p.ClearDefaultParams {
		updates["default_params"] = nil
	} else if p.DefaultParams != nil {
		raw, err := json.Marshal(*p.DefaultParams)
		if err != nil {
			return nil, err
		}
		updates["default_params"] = json.RawMessage(raw)
	}
	if p.TimeoutSeconds != nil {
		updates["timeout_seconds"] = *p.TimeoutSeconds
	}
	if p.MaxRetries != nil {
		updates["max_retries"] = *p.MaxRetries
	}
	if p.RetryBackoff != nil {
		raw, err := json.Marshal(*p.RetryBackoff)
		if err != nil {
			return nil, err
		}
		updates["retry_backoff"] = json.RawMessage(raw)
	}
	if p.ConcurrencyPolicy != nil {
		updates["concurrency_policy"] = *p.ConcurrencyPolicy
	}
	if p.ConcurrencyScope != nil {
		updates["concurrency_scope"] = *p.ConcurrencyScope
	}
	if p.MaxConcurrency != nil {
		updates["max_concurrency"] = *p.MaxConcurrency
	}
	if p.QueueMax != nil {
		updates["queue_max"] = *p.QueueMax
	}
	if p.MisfirePolicy != nil {
		updates["misfire_policy"] = *p.MisfirePolicy
	}
	if p.MisfireThresholdSeconds != nil {
		updates["misfire_threshold_seconds"] = *p.MisfireThresholdSeconds
	}
	if p.CatchUpMax != nil {
		updates["catch_up_max"] = *p.CatchUpMax
	}
	if p.DispatchStrategy != nil {
		updates["dispatch_strategy"] = *p.DispatchStrategy
	}
	if p.ConfigSource != nil {
		updates["config_source"] = *p.ConfigSource
	}

	res := s.db.WithContext(ctx).Model(&model.Schedule{}).
		Where("id = ? AND job_id = ? AND version = ?", id, jobID, p.ExpectedVersion).
		Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := s.GetSchedule(ctx, jobID, id); err != nil {
			return nil, err
		}
		return nil, ErrConflict
	}
	return s.GetSchedule(ctx, jobID, id)
}

func (s *Store) SoftDisableSchedule(ctx context.Context, jobID, id, updatedBy string, expectedVersion uint) (*model.Schedule, error) {
	enabled := false
	return s.PatchScheduleCAS(ctx, jobID, id, SchedulePatch{
		Enabled:         &enabled,
		UpdatedBy:       updatedBy,
		ExpectedVersion: expectedVersion,
	})
}

func (s *Store) CountScheduleExecutions(ctx context.Context, scheduleID string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Table("executions").Where("schedule_id = ?", scheduleID).Count(&n).Error
	return n, err
}

func (s *Store) DeleteSchedule(ctx context.Context, jobID, id string) error {
	res := s.db.WithContext(ctx).Where("id = ? AND job_id = ?", id, jobID).Delete(&model.Schedule{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) OverwriteScheduleCron(ctx context.Context, jobID, id, cron, timezone, updatedBy string) (*model.Schedule, error) {
	updates := map[string]any{
		"cron_expression": cron,
		"enabled":         true,
		"updated_by":      updatedBy,
		"version":         gorm.Expr("version + 1"),
	}
	if timezone != "" {
		updates["timezone"] = timezone
	}
	res := s.db.WithContext(ctx).Model(&model.Schedule{}).
		Where("id = ? AND job_id = ?", id, jobID).
		Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := s.GetSchedule(ctx, jobID, id); err != nil {
			return nil, err
		}
		return nil, ErrNotFound
	}
	return s.GetSchedule(ctx, jobID, id)
}

func (s *Store) UpdateScheduleTimezone(ctx context.Context, jobID, id, timezone, updatedBy string) (*model.Schedule, error) {
	res := s.db.WithContext(ctx).Model(&model.Schedule{}).
		Where("id = ? AND job_id = ?", id, jobID).
		Updates(map[string]any{
			"timezone":   timezone,
			"updated_by": updatedBy,
			"version":    gorm.Expr("version + 1"),
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := s.GetSchedule(ctx, jobID, id); err != nil {
			return nil, err
		}
		return nil, ErrNotFound
	}
	return s.GetSchedule(ctx, jobID, id)
}

func (s *Store) DisableSchedule(ctx context.Context, jobID, id, updatedBy string) (*model.Schedule, error) {
	res := s.db.WithContext(ctx).Model(&model.Schedule{}).
		Where("id = ? AND job_id = ? AND enabled = ?", id, jobID, true).
		Updates(map[string]any{
			"enabled":    false,
			"updated_by": updatedBy,
			"version":    gorm.Expr("version + 1"),
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := s.GetSchedule(ctx, jobID, id); err != nil {
			return nil, err
		}
		return s.GetSchedule(ctx, jobID, id)
	}
	return s.GetSchedule(ctx, jobID, id)
}
