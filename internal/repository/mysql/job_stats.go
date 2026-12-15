package mysql

import (
	"context"
	"strings"
	"time"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
)

// JobStatsFilter 与任务列表相同的筛选，另加调度有无。
// Directory 为 nil 表示不限；指向空字符串表示未归类。
// Schedule 为空、on（有启用调度）或 off（没有启用调度）。
type JobStatsFilter struct {
	ServiceID string
	Keyword   string
	Status    string
	Enabled   *bool
	Directory *string
	Schedule  string
}

// JobStatsResult 任务注册状态、最近一次执行状态，以及这些任务的执行趋势。
type JobStatsResult struct {
	ByStatus              map[string]int64
	ByLastExecutionStatus map[string]int64
	Days                  []ExecutionDayAgg
}

func jobStatsWhere(f JobStatsFilter, acl clientacl.Filter) (string, []any) {
	parts := make([]string, 0, 8)
	args := make([]any, 0, 12)
	if sid := strings.TrimSpace(f.ServiceID); sid != "" {
		parts = append(parts, "j.service_id = ?")
		args = append(args, sid)
	}
	if frag, fragArgs := clientacl.JobScopeSQL("j.service_id", "j.code", acl); frag != "" {
		parts = append(parts, frag)
		args = append(args, fragArgs...)
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := likePat(kw)
		parts = append(parts, "("+asUTF8("j.id")+" LIKE ? OR "+asUTF8("j.code")+" LIKE ? OR j.name LIKE ? OR "+asUTF8("j.handler")+" LIKE ? OR EXISTS (SELECT 1 FROM services s WHERE s.id = j.service_id AND ("+asUTF8("s.code")+" LIKE ? OR s.name LIKE ?)))")
		args = append(args, like, like, like, like, like, like)
	}
	if st := strings.TrimSpace(f.Status); st != "" {
		parts = append(parts, "j.status = ?")
		args = append(args, st)
	}
	if f.Enabled != nil {
		bit := 0
		if *f.Enabled {
			bit = 1
		}
		parts = append(parts, "j.enabled = ?")
		args = append(args, bit)
	}
	if f.Directory != nil {
		if strings.TrimSpace(*f.Directory) == "" {
			parts = append(parts, "j.directory_id IS NULL")
		} else {
			parts = append(parts, "j.directory_id = ?")
			args = append(args, strings.TrimSpace(*f.Directory))
		}
	}
	switch strings.TrimSpace(f.Schedule) {
	case "on":
		parts = append(parts, "EXISTS (SELECT 1 FROM schedules sc WHERE sc.job_id = j.id AND sc.enabled = 1)")
	case "off":
		parts = append(parts, "NOT EXISTS (SELECT 1 FROM schedules sc WHERE sc.job_id = j.id AND sc.enabled = 1)")
	}
	if len(parts) == 0 {
		return "1 = 1", args
	}
	return strings.Join(parts, " AND "), args
}

// JobStats 按任务筛选聚合。最近执行取 created_at、id 最新的一条；没有执行记为 NONE。
func (s *Store) JobStats(ctx context.Context, f JobStatsFilter, from, to time.Time, acl clientacl.Filter) (*JobStatsResult, error) {
	where, args := jobStatsWhere(f, acl)
	byStatus, err := s.countJobsByStatus(ctx, where, args)
	if err != nil {
		return nil, err
	}
	byLast, err := s.countJobsByLastExecution(ctx, where, args)
	if err != nil {
		return nil, err
	}
	days, err := s.aggregateJobExecutionDays(ctx, where, args, from, to)
	if err != nil {
		return nil, err
	}
	return &JobStatsResult{
		ByStatus:              byStatus,
		ByLastExecutionStatus: byLast,
		Days:                  days,
	}, nil
}

type jobStatusCount struct {
	Status string `gorm:"column:status"`
	Cnt    int64  `gorm:"column:cnt"`
}

func (s *Store) countJobsByStatus(ctx context.Context, where string, args []any) (map[string]int64, error) {
	var rows []jobStatusCount
	err := s.db.WithContext(ctx).Raw(
		`SELECT j.status AS status, COUNT(*) AS cnt FROM jobs AS j WHERE `+where+` GROUP BY j.status`,
		args...,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, row := range rows {
		if row.Status == "" {
			continue
		}
		out[row.Status] = row.Cnt
	}
	return out, nil
}

func (s *Store) countJobsByLastExecution(ctx context.Context, where string, args []any) (map[string]int64, error) {
	// 先按任务取出最近一条执行，再在外层分组。
	// 不能 GROUP BY status：jobs.status 同名，会把整组收成任意一条执行状态。
	q := `
		SELECT last_status AS status, COUNT(*) AS cnt FROM (
			SELECT COALESCE((
				SELECT e.status FROM executions e
				WHERE e.job_id = j.id
				ORDER BY e.created_at DESC, e.id DESC
				LIMIT 1
			), 'NONE') AS last_status
			FROM jobs AS j
			WHERE ` + where + `
		) AS per_job
		GROUP BY last_status`
	var rows []jobStatusCount
	if err := s.db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, row := range rows {
		key := row.Status
		if key == "" {
			key = "NONE"
		}
		out[key] = row.Cnt
	}
	return out, nil
}

type executionDayRow struct {
	Day      string `gorm:"column:day"`
	Total    int64  `gorm:"column:total"`
	Success  int64  `gorm:"column:success"`
	Failed   int64  `gorm:"column:failed"`
	Canceled int64  `gorm:"column:canceled"`
	Running  int64  `gorm:"column:running"`
}

func (s *Store) aggregateJobExecutionDays(ctx context.Context, where string, filterArgs []any, from, to time.Time) ([]ExecutionDayAgg, error) {
	q := `
		SELECT DATE_FORMAT(DATE_ADD(e.created_at, INTERVAL 8 HOUR), '%Y-%m-%d') AS day,
			COUNT(*) AS total,
			CAST(COALESCE(SUM(e.status = ?), 0) AS SIGNED) AS success,
			CAST(COALESCE(SUM(e.status IN (?, ?)), 0) AS SIGNED) AS failed,
			CAST(COALESCE(SUM(e.status = ?), 0) AS SIGNED) AS canceled,
			CAST(COALESCE(SUM(e.status IN (?, ?, ?, ?, ?)), 0) AS SIGNED) AS running
		FROM executions AS e
		INNER JOIN jobs AS j ON j.id = e.job_id
		WHERE e.created_at >= ? AND e.created_at < ? AND ` + where + `
		GROUP BY DATE_FORMAT(DATE_ADD(e.created_at, INTERVAL 8 HOUR), '%Y-%m-%d')`
	args := []any{
		model.ExecStatusSucceeded,
		model.ExecStatusFailed, model.ExecStatusTimedOut,
		model.ExecStatusCancelled,
		model.ExecStatusPending, model.ExecStatusQueued, model.ExecStatusDispatching, model.ExecStatusRunning, model.ExecStatusRetryWait,
		from, to,
	}
	args = append(args, filterArgs...)
	var aggs []executionDayRow
	if err := s.db.WithContext(ctx).Raw(q, args...).Scan(&aggs).Error; err != nil {
		return nil, err
	}
	byDay := map[string]executionDayRow{}
	for _, row := range aggs {
		byDay[row.Day] = row
	}
	return fillExecutionDayRange(from, to, byDay), nil
}

// fillExecutionDayRange 按上海自然日补齐空日，规则与 aggregateExecutionDays 一致。
func fillExecutionDayRange(from, to time.Time, byDay map[string]executionDayRow) []ExecutionDayAgg {
	loc := shanghaiLocation()
	startLocal := from.In(loc)
	endLocal := to.In(loc)
	dayCursor := time.Date(startLocal.Year(), startLocal.Month(), startLocal.Day(), 0, 0, 0, 0, loc)
	lastDay := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(), 0, 0, 0, 0, loc)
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
	return out
}
