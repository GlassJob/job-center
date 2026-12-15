package mysql

import (
	"context"
	"time"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
)

const overviewTZ = "Asia/Shanghai"
const overviewMaxRange = 90 * 24 * time.Hour

func shanghaiLocation() *time.Location {
	loc, err := time.LoadLocation(overviewTZ)
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}

// OverviewRange 规范化 from/to；缺省近 7×24h，最长 90 天。
func OverviewRange(from, to *time.Time) (time.Time, time.Time) {
	now := time.Now().UTC()
	end := now
	start := now.Add(-7 * 24 * time.Hour)
	if to != nil && !to.IsZero() {
		end = to.UTC()
	}
	if from != nil && !from.IsZero() {
		start = from.UTC()
	}
	if !end.After(start) {
		end = start.Add(time.Hour)
	}
	if end.Sub(start) > overviewMaxRange {
		start = end.Add(-overviewMaxRange)
	}
	return start, end
}

func (s *Store) GetOverview(ctx context.Context, from, to *time.Time) (*model.Overview, error) {
	out := &model.Overview{
		Upcoming:           []model.OverviewUpcomingItem{},
		RecentFailed:       []model.OverviewFailedItem{},
		ExecutionDays:      []model.OverviewExecutionDay{},
		UnhealthyInstances: []model.OverviewUnhealthyInstance{},
	}
	db := s.db.WithContext(ctx)

	if err := db.Model(&model.Service{}).Count(&out.ServiceCount).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.Job{}).Count(&out.JobCount).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.Job{}).Where("enabled = ?", true).Count(&out.EnabledJobCount).Error; err != nil {
		return nil, err
	}

	type statusCount struct {
		Status string `gorm:"column:status"`
		Cnt    int64  `gorm:"column:cnt"`
	}
	var instRows []statusCount
	if err := db.Model(&model.Instance{}).Select("status, COUNT(*) AS cnt").Group("status").Scan(&instRows).Error; err != nil {
		return nil, err
	}
	for _, r := range instRows {
		switch r.Status {
		case model.InstanceStatusRegistering:
			out.InstanceCounts.Registering = r.Cnt
		case model.InstanceStatusOnline:
			out.InstanceCounts.Online = r.Cnt
		case model.InstanceStatusSuspect:
			out.InstanceCounts.Suspect = r.Cnt
		case model.InstanceStatusOffline:
			out.InstanceCounts.Offline = r.Cnt
		case model.InstanceStatusDraining:
			out.InstanceCounts.Draining = r.Cnt
		}
	}

	loc := shanghaiLocation()
	nowLocal := time.Now().In(loc)
	dayStartLocal := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	dayEndLocal := dayStartLocal.Add(24 * time.Hour)
	dayStart := dayStartLocal.UTC()
	dayEnd := dayEndLocal.UTC()

	if err := db.Model(&model.Execution{}).
		Where("created_at >= ? AND created_at < ?", dayStart, dayEnd).
		Count(&out.ExecutionToday.Total).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.Execution{}).
		Where("created_at >= ? AND created_at < ? AND status IN ?", dayStart, dayEnd,
			[]string{model.ExecStatusPending, model.ExecStatusQueued, model.ExecStatusDispatching, model.ExecStatusRunning, model.ExecStatusRetryWait}).
		Count(&out.ExecutionToday.Running).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.Execution{}).
		Where("created_at >= ? AND created_at < ? AND status = ?", dayStart, dayEnd, model.ExecStatusSucceeded).
		Count(&out.ExecutionToday.Success).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.Execution{}).
		Where("created_at >= ? AND created_at < ? AND status IN ?", dayStart, dayEnd,
			[]string{model.ExecStatusFailed, model.ExecStatusTimedOut}).
		Count(&out.ExecutionToday.Failed).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.Execution{}).
		Where("created_at >= ? AND created_at < ? AND status = ?", dayStart, dayEnd, model.ExecStatusCancelled).
		Count(&out.ExecutionToday.Canceled).Error; err != nil {
		return nil, err
	}

	if err := db.Raw(`
		SELECT sch.id AS schedule_id, sch.code AS schedule_code, sch.name AS schedule_name,
			sch.cron_expression, sch.timezone, sch.next_fire_at,
			j.id AS job_id, j.code AS job_code, j.name AS job_name,
			svc.id AS service_id, svc.code AS service_code, svc.name AS service_name
		FROM schedules sch
		INNER JOIN jobs j ON j.id = sch.job_id
		INNER JOIN services svc ON svc.id = j.service_id
		WHERE sch.enabled = 1 AND sch.next_fire_at IS NOT NULL
		ORDER BY sch.next_fire_at ASC
		LIMIT 8`).Scan(&out.Upcoming).Error; err != nil {
		return nil, err
	}
	if out.Upcoming == nil {
		out.Upcoming = []model.OverviewUpcomingItem{}
	}

	if err := db.Raw(`
		SELECT e.id AS execution_id, e.status, e.error_code, e.error_message, e.finished_at,
			e.job_id, e.job_code, COALESCE(j.name,'') AS job_name,
			e.service_id, COALESCE(svc.code,'') AS service_code, COALESCE(svc.name,'') AS service_name
		FROM executions e
		LEFT JOIN jobs j ON j.id = e.job_id
		LEFT JOIN services svc ON svc.id = e.service_id
		WHERE e.status IN (?, ?)
		ORDER BY COALESCE(e.finished_at, e.updated_at) DESC
		LIMIT 10`, model.ExecStatusFailed, model.ExecStatusTimedOut).Scan(&out.RecentFailed).Error; err != nil {
		return nil, err
	}
	if out.RecentFailed == nil {
		out.RecentFailed = []model.OverviewFailedItem{}
	}

	rangeStart, rangeEnd := OverviewRange(from, to)
	days, err := s.aggregateExecutionDays(ctx, rangeStart, rangeEnd, "", "", clientacl.Filter{})
	if err != nil {
		return nil, err
	}
	out.ExecutionDays = make([]model.OverviewExecutionDay, 0, len(days))
	for _, d := range days {
		out.ExecutionDays = append(out.ExecutionDays, model.OverviewExecutionDay{
			Date: d.Date, Total: d.Total, Success: d.Success, Failed: d.Failed,
			Canceled: d.Canceled, Running: d.Running,
		})
	}

	if err := db.Raw(`
		SELECT i.id, i.instance_key, i.status, i.last_heartbeat_at,
			i.service_id, COALESCE(svc.code,'') AS service_code, COALESCE(svc.name,'') AS service_name
		FROM instances i
		LEFT JOIN services svc ON svc.id = i.service_id
		WHERE i.status <> ?
		ORDER BY i.updated_at DESC
		LIMIT 8`, model.InstanceStatusOnline).Scan(&out.UnhealthyInstances).Error; err != nil {
		return nil, err
	}
	if out.UnhealthyInstances == nil {
		out.UnhealthyInstances = []model.OverviewUnhealthyInstance{}
	}
	return out, nil
}

// ExecutionDayAgg 按上海自然日分桶的执行统计。
type ExecutionDayAgg struct {
	Date     string
	Total    int64
	Success  int64
	Failed   int64
	Canceled int64
	Running  int64
}

func (s *Store) aggregateExecutionDays(ctx context.Context, from, to time.Time, serviceID, jobID string, acl clientacl.Filter) ([]ExecutionDayAgg, error) {
	loc := shanghaiLocation()
	type dayAgg struct {
		Day      string `gorm:"column:day"`
		Total    int64  `gorm:"column:total"`
		Success  int64  `gorm:"column:success"`
		Failed   int64  `gorm:"column:failed"`
		Canceled int64  `gorm:"column:canceled"`
		Running  int64  `gorm:"column:running"`
	}
	// 中国无夏令时，用 +8 小时对齐 Asia/Shanghai 自然日（避免依赖 mysql 时区表）。
	q := `
		SELECT DATE_FORMAT(DATE_ADD(created_at, INTERVAL 8 HOUR), '%Y-%m-%d') AS day,
			COUNT(*) AS total,
			CAST(COALESCE(SUM(status = ?), 0) AS SIGNED) AS success,
			CAST(COALESCE(SUM(status IN (?, ?)), 0) AS SIGNED) AS failed,
			CAST(COALESCE(SUM(status = ?), 0) AS SIGNED) AS canceled,
			CAST(COALESCE(SUM(status IN (?, ?, ?, ?, ?)), 0) AS SIGNED) AS running
		FROM executions
		WHERE created_at >= ? AND created_at < ?`
	args := []any{
		model.ExecStatusSucceeded,
		model.ExecStatusFailed, model.ExecStatusTimedOut,
		model.ExecStatusCancelled,
		model.ExecStatusPending, model.ExecStatusQueued, model.ExecStatusDispatching, model.ExecStatusRunning, model.ExecStatusRetryWait,
		from, to,
	}
	if serviceID != "" {
		q += ` AND service_id = ?`
		args = append(args, serviceID)
	}
	if jobID != "" {
		q += ` AND job_id = ?`
		args = append(args, jobID)
	}
	if frag, fragArgs := clientacl.JobScopeSQL("service_id", "job_code", acl); frag != "" {
		q += ` AND ` + frag
		args = append(args, fragArgs...)
	}
	q += ` GROUP BY DATE_FORMAT(DATE_ADD(created_at, INTERVAL 8 HOUR), '%Y-%m-%d')`

	var aggs []dayAgg
	if err := s.db.WithContext(ctx).Raw(q, args...).Scan(&aggs).Error; err != nil {
		return nil, err
	}
	byDay := map[string]dayAgg{}
	for _, row := range aggs {
		byDay[row.Day] = row
	}

	startLocal := from.In(loc)
	endLocal := to.In(loc)
	dayCursor := time.Date(startLocal.Year(), startLocal.Month(), startLocal.Day(), 0, 0, 0, 0, loc)
	lastDay := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(), 0, 0, 0, 0, loc)
	// to 为开区间语义时，若正好落在日界则上一自然日已是最后一天
	if !endLocal.After(lastDay) && endLocal.Equal(lastDay) {
		lastDay = lastDay.AddDate(0, 0, -1)
	}
	out := make([]ExecutionDayAgg, 0, int(lastDay.Sub(dayCursor).Hours()/24)+1)
	for !dayCursor.After(lastDay) {
		key := dayCursor.Format("2006-01-02")
		row := byDay[key]
		out = append(out, ExecutionDayAgg{
			Date: key, Total: row.Total, Success: row.Success, Failed: row.Failed,
			Canceled: row.Canceled, Running: row.Running,
		})
		dayCursor = dayCursor.AddDate(0, 0, 1)
	}
	return out, nil
}

// ExecutionStats 执行聚合统计。
type ExecutionStats struct {
	Days      []ExecutionDayAgg
	ByStatus  map[string]int64
	HeatGrain string
	HeatDays  []string
	Heatmap   []model.HeatCell
}

func (s *Store) GetExecutionStats(ctx context.Context, from, to time.Time, serviceID, jobID string, acl clientacl.Filter) (*ExecutionStats, error) {
	start, end := OverviewRange(&from, &to)
	days, err := s.aggregateExecutionDays(ctx, start, end, serviceID, jobID, acl)
	if err != nil {
		return nil, err
	}
	type statusCount struct {
		Status string `gorm:"column:status"`
		Cnt    int64  `gorm:"column:cnt"`
	}
	q := s.db.WithContext(ctx).Model(&model.Execution{}).
		Select("status, COUNT(*) AS cnt").
		Where("created_at >= ? AND created_at < ?", start, end)
	if serviceID != "" {
		q = q.Where("service_id = ?", serviceID)
	}
	if jobID != "" {
		q = q.Where("job_id = ?", jobID)
	}
	q = clientacl.ApplyJobScope(q, "service_id", "job_code", acl)
	var rows []statusCount
	if err := q.Group("status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	byStatus := map[string]int64{}
	for _, r := range rows {
		byStatus[r.Status] = r.Cnt
	}
	heatGrain, heatDays, heatmap, err := s.aggregateExecutionHeat(ctx, start, end, serviceID, jobID, acl)
	if err != nil {
		return nil, err
	}
	return &ExecutionStats{Days: days, ByStatus: byStatus, HeatGrain: heatGrain, HeatDays: heatDays, Heatmap: heatmap}, nil
}

func (s *Store) aggregateExecutionHeat(ctx context.Context, from, to time.Time, serviceID, jobID string, acl clientacl.Filter) (string, []string, []model.HeatCell, error) {
	byMinute := heatByMinute(from, to)
	selectMinute := ""
	groupMinute := ""
	if byMinute {
		selectMinute = ", MINUTE(DATE_ADD(created_at, INTERVAL 8 HOUR)) AS minute"
		groupMinute = ", MINUTE(DATE_ADD(created_at, INTERVAL 8 HOUR))"
	}
	q := `
		SELECT DATE_FORMAT(DATE_ADD(created_at, INTERVAL 8 HOUR), '%Y-%m-%d') AS day,
			HOUR(DATE_ADD(created_at, INTERVAL 8 HOUR)) AS hour` + selectMinute + `,
			COUNT(*) AS cnt
		FROM executions
		WHERE created_at >= ? AND created_at < ?`
	args := []any{from, to}
	if serviceID != "" {
		q += ` AND service_id = ?`
		args = append(args, serviceID)
	}
	if jobID != "" {
		q += ` AND job_id = ?`
		args = append(args, jobID)
	}
	if frag, fragArgs := clientacl.JobScopeSQL("service_id", "job_code", acl); frag != "" {
		q += ` AND ` + frag
		args = append(args, fragArgs...)
	}
	q += ` GROUP BY DATE_FORMAT(DATE_ADD(created_at, INTERVAL 8 HOUR), '%Y-%m-%d'), HOUR(DATE_ADD(created_at, INTERVAL 8 HOUR))` + groupMinute
	return scanHeat(s, ctx, q, args, from, to, byMinute)
}
