package service

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
	"github.com/GlassJob/job-center/internal/pkg/idgen"
	"github.com/GlassJob/job-center/internal/repository/mysql"
)

var jobCodeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,127}$`)

type Jobs struct {
	store      *mysql.Store
	schedules  *Schedules
	executions *Executions
}

func NewJobs(store *mysql.Store) *Jobs {
	return &Jobs{store: store}
}

func (s *Jobs) SetSchedules(schedules *Schedules) {
	s.schedules = schedules
}

func (s *Jobs) SetExecutions(executions *Executions) {
	s.executions = executions
}

type CreateJobInput struct {
	Code                  string  `json:"code"`
	Name                  string  `json:"name"`
	Description           string  `json:"description"`
	Enabled               *bool   `json:"enabled"`
	DefaultTimeoutSeconds *uint   `json:"default_timeout_seconds"`
	DirectoryID           *string `json:"directory_id"`
}

type PatchJobInput struct {
	Name                  *string `json:"name"`
	Description           *string `json:"description"`
	Enabled               *bool   `json:"enabled"`
	DefaultTimeoutSeconds *uint   `json:"default_timeout_seconds"`
	ExecutorCronPriority  *bool   `json:"executor_cron_priority"`
	DirectoryID           *string `json:"directory_id"`
}

func (s *Jobs) ensureService(ctx context.Context, serviceID string) error {
	svc, err := s.store.GetService(ctx, serviceID)
	if errors.Is(err, mysql.ErrNotFound) {
		return NotFoundf("服务")
	}
	if err != nil {
		return err
	}
	if svc.Status == model.ServiceStatusDisabled {
		return Invalidf("服务已禁用")
	}
	return nil
}

func (s *Jobs) ensureServiceExists(ctx context.Context, serviceID string) error {
	_, err := s.store.GetService(ctx, serviceID)
	if errors.Is(err, mysql.ErrNotFound) {
		return NotFoundf("服务")
	}
	return err
}

func (s *Jobs) List(ctx context.Context, serviceID, keyword, status, enabledRaw string, directory *string, page, limit int) ([]model.JobView, int64, error) {
	if sid := strings.TrimSpace(serviceID); sid != "" {
		if err := s.ensureServiceExists(ctx, sid); err != nil {
			return nil, 0, err
		}
	}
	if status != "" && status != model.JobStatusActive && status != model.JobStatusOrphaned && status != model.JobStatusDisabled {
		return nil, 0, Invalidf("状态")
	}
	var enabled *bool
	if strings.TrimSpace(enabledRaw) != "" {
		v, err := strconv.ParseBool(strings.TrimSpace(enabledRaw))
		if err != nil {
			return nil, 0, Invalidf("enabled 参数")
		}
		enabled = &v
	}
	return s.listJobs(ctx, serviceID, keyword, status, enabled, directory, page, limit, true)
}

// ListGlobal 全局任务列表，附带服务字段、调度摘要与最近执行。
func (s *Jobs) ListGlobal(ctx context.Context, serviceID, keyword, status, enabledRaw string, directory *string, page, limit int) ([]model.JobView, int64, error) {
	if sid := strings.TrimSpace(serviceID); sid != "" {
		if err := s.ensureServiceExists(ctx, sid); err != nil {
			return nil, 0, err
		}
	}
	if status != "" && status != model.JobStatusActive && status != model.JobStatusOrphaned && status != model.JobStatusDisabled {
		return nil, 0, Invalidf("状态")
	}
	var enabled *bool
	if strings.TrimSpace(enabledRaw) != "" {
		v, err := strconv.ParseBool(strings.TrimSpace(enabledRaw))
		if err != nil {
			return nil, 0, Invalidf("enabled 参数")
		}
		enabled = &v
	}
	return s.listJobs(ctx, serviceID, keyword, status, enabled, directory, page, limit, true)
}

// Stats 按任务列表同口径聚合。schedule 仅统计接口支持：on 有启用调度，off 没有。
// from/to 缺省近 7×24h，最长 90 天（超出则截到结束时间前 90 天）。
func (s *Jobs) Stats(ctx context.Context, serviceID, keyword, status, enabledRaw, schedule, fromRaw, toRaw string, directory *string) (*model.JobStatsView, error) {
	if sid := strings.TrimSpace(serviceID); sid != "" {
		if err := s.ensureServiceExists(ctx, sid); err != nil {
			return nil, err
		}
	}
	if status != "" && status != model.JobStatusActive && status != model.JobStatusOrphaned && status != model.JobStatusDisabled {
		return nil, Invalidf("状态")
	}
	schedule = strings.TrimSpace(schedule)
	if schedule != "" && schedule != "on" && schedule != "off" {
		return nil, Invalidf("schedule 参数")
	}
	var enabled *bool
	if strings.TrimSpace(enabledRaw) != "" {
		v, err := strconv.ParseBool(strings.TrimSpace(enabledRaw))
		if err != nil {
			return nil, Invalidf("enabled 参数")
		}
		enabled = &v
	}
	from, err := parseOptionalTime("from", fromRaw)
	if err != nil {
		return nil, err
	}
	to, err := parseOptionalTime("to", toRaw)
	if err != nil {
		return nil, err
	}
	if from != nil && to != nil && !from.Before(*to) {
		return nil, Invalidf("开始时间必须早于结束时间")
	}
	start, end := mysql.OverviewRange(from, to)
	raw, err := s.store.JobStats(ctx, mysql.JobStatsFilter{
		ServiceID: serviceID,
		Keyword:   keyword,
		Status:    status,
		Enabled:   enabled,
		Directory: directory,
		Schedule:  schedule,
	}, start, end, clientacl.FilterFrom(ctx))
	if err != nil {
		return nil, err
	}
	out := &model.JobStatsView{
		ByStatus:              raw.ByStatus,
		ByLastExecutionStatus: raw.ByLastExecutionStatus,
		Days:                  make([]model.ExecutionStatsDay, 0, len(raw.Days)),
	}
	if out.ByStatus == nil {
		out.ByStatus = map[string]int64{}
	}
	if out.ByLastExecutionStatus == nil {
		out.ByLastExecutionStatus = map[string]int64{}
	}
	for _, d := range raw.Days {
		out.Days = append(out.Days, model.ExecutionStatsDay{
			Date: d.Date, Total: d.Total, Success: d.Success, Failed: d.Failed,
			Canceled: d.Canceled, Running: d.Running,
		})
	}
	return out, nil
}

func (s *Jobs) listJobs(ctx context.Context, serviceID, keyword, status string, enabled *bool, directory *string, page, limit int, enrich bool) ([]model.JobView, int64, error) {
	list, total, err := s.store.ListJobs(ctx, serviceID, keyword, status, enabled, directory, page, limit, clientacl.FilterFrom(ctx))
	if err != nil {
		return nil, 0, err
	}
	out := make([]model.JobView, 0, len(list))
	jobIDs := make([]string, 0, len(list))
	for i := range list {
		v := list[i].View()
		v.ServiceCode = list[i].ServiceCode
		v.ServiceName = list[i].ServiceName
		out = append(out, v)
		jobIDs = append(jobIDs, list[i].ID)
	}
	if err := s.fillJobPaths(ctx, out); err != nil {
		return nil, 0, err
	}
	if !enrich || len(jobIDs) == 0 {
		return out, total, nil
	}

	schedules, err := s.store.ListSchedulesByJobIDs(ctx, jobIDs)
	if err != nil {
		return nil, 0, err
	}
	byJob := map[string][]model.ScheduleSummary{}
	for i := range schedules {
		sch := schedules[i]
		byJob[sch.JobID] = append(byJob[sch.JobID], model.ScheduleSummary{
			ID: sch.ID, Code: sch.Code, Name: sch.Name, Enabled: sch.Enabled,
			CronExpression: sch.CronExpression, Timezone: sch.Timezone,
			TimeoutSeconds: sch.TimeoutSeconds, MaxRetries: sch.MaxRetries,
			MisfirePolicy: sch.MisfirePolicy, ConcurrencyPolicy: sch.ConcurrencyPolicy,
			NextFireAt: sch.NextFireAt, LastFireAt: sch.LastFireAt,
		})
	}
	latest, err := s.store.LatestExecutionByJobIDs(ctx, jobIDs)
	if err != nil {
		return nil, 0, err
	}
	for i := range out {
		if sum, ok := byJob[out[i].ID]; ok {
			out[i].Schedules = sum
		} else {
			out[i].Schedules = []model.ScheduleSummary{}
		}
		if ex, ok := latest[out[i].ID]; ok {
			id := ex.ID
			out[i].LastExecutionID = &id
			out[i].LastExecutionStatus = ex.Status
			at := ex.CreatedAt
			if ex.FinishedAt != nil {
				at = *ex.FinishedAt
			} else if ex.StartedAt != nil {
				at = *ex.StartedAt
			}
			out[i].LastExecutionAt = &at
		}
	}
	return out, total, nil
}

func (s *Jobs) Get(ctx context.Context, serviceID, id string) (*model.JobView, error) {
	j, err := s.store.GetJob(ctx, serviceID, id)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	v := j.View()
	s.fillOneJobPath(ctx, &v)
	if svc, err := s.store.GetService(ctx, j.ServiceID); err == nil {
		v.ServiceCode = svc.Code
		v.ServiceName = svc.Name
	} else if err != nil && !errors.Is(err, mysql.ErrNotFound) {
		return nil, err
	}
	schedules, err := s.store.ListSchedulesByJobIDs(ctx, []string{j.ID})
	if err != nil {
		return nil, err
	}
	v.Schedules = make([]model.ScheduleSummary, 0, len(schedules))
	for i := range schedules {
		sch := schedules[i]
		v.Schedules = append(v.Schedules, model.ScheduleSummary{
			ID: sch.ID, Code: sch.Code, Name: sch.Name, Enabled: sch.Enabled,
			CronExpression: sch.CronExpression, Timezone: sch.Timezone,
			TimeoutSeconds: sch.TimeoutSeconds, MaxRetries: sch.MaxRetries,
			MisfirePolicy: sch.MisfirePolicy, ConcurrencyPolicy: sch.ConcurrencyPolicy,
			NextFireAt: sch.NextFireAt, LastFireAt: sch.LastFireAt,
		})
	}
	rows, _, err := s.store.ListExecutions(ctx, mysql.ListExecutionsFilter{
		ServiceID: serviceID, JobID: id, Page: 1, Limit: 5,
	})
	if err != nil {
		return nil, err
	}
	v.RecentExecutions = make([]model.ExecutionView, 0, len(rows))
	for i := range rows {
		ev := rows[i].View(nil)
		ev.JobName = rows[i].JobName
		ev.ServiceCode = rows[i].ServiceCode
		ev.ServiceName = rows[i].ServiceName
		ev.Params = nil
		ev.Result = nil
		v.RecentExecutions = append(v.RecentExecutions, ev)
	}
	return &v, nil
}

func (s *Jobs) Create(ctx context.Context, serviceID string, in CreateJobInput) (*model.JobView, error) {
	if err := s.ensureService(ctx, serviceID); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(in.Code)
	name := strings.TrimSpace(in.Name)
	if !jobCodeRe.MatchString(code) {
		return nil, Invalidf("编码")
	}
	if !clientacl.JobAllowed(clientacl.AllowedJobsFrom(ctx), serviceID, code) {
		return nil, Forbiddenf("无权创建该任务编码")
	}
	if name == "" || len(name) > 128 {
		return nil, Invalidf("名称")
	}
	desc := strings.TrimSpace(in.Description)
	if len(desc) > 1000 {
		return nil, Invalidf("描述")
	}
	if in.DefaultTimeoutSeconds != nil {
		return nil, Invalidf("超时由任务声明，不能修改")
	}
	timeout := uint(0)
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	var directoryID *string
	if in.DirectoryID != nil && strings.TrimSpace(*in.DirectoryID) != "" {
		id := strings.TrimSpace(*in.DirectoryID)
		if err := NewDirectories(s.store).AssignJobDirectory(ctx, serviceID, id); err != nil {
			return nil, err
		}
		directoryID = &id
	}
	taken, err := s.store.ExistsJobCode(ctx, serviceID, code, "")
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, Conflictf("编码已存在")
	}
	j := &model.Job{
		ID:                    idgen.New(),
		ServiceID:             serviceID,
		Code:                  code,
		Name:                  name,
		Description:           desc,
		DirectoryID:           directoryID,
		Enabled:               enabled,
		IdempotencyMode:       model.IdempotencyModeUnknown,
		SupportsTimeout:       true,
		DefaultTimeoutSeconds: timeout,
		Capabilities:          map[string]any{},
		Status:                model.JobStatusActive,
		ExecutorCronPriority:  true,
	}
	if err := s.store.CreateJob(ctx, j); err != nil {
		if errors.Is(err, mysql.ErrConflict) {
			return nil, ErrConflict
		}
		return nil, err
	}
	got, err := s.store.GetJob(ctx, serviceID, j.ID)
	if err != nil {
		return nil, err
	}
	v := got.View()
	s.fillOneJobPath(ctx, &v)
	return &v, nil
}

func (s *Jobs) Patch(ctx context.Context, serviceID, id string, in PatchJobInput) (*model.JobView, error) {
	var prevEnabled *bool
	if in.Enabled != nil {
		cur, err := s.store.GetJob(ctx, serviceID, id)
		if errors.Is(err, mysql.ErrNotFound) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		prevEnabled = &cur.Enabled
	}
	p := mysql.JobPatch{BumpMetadataVersion: true}
	changed := false
	meta := false
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 128 {
			return nil, Invalidf("名称")
		}
		p.Name = &n
		changed = true
		meta = true
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if len(d) > 1000 {
			return nil, Invalidf("描述")
		}
		p.Description = &d
		changed = true
		meta = true
	}
	if in.Enabled != nil {
		p.Enabled = in.Enabled
		changed = true
		meta = true
	}
	if in.DefaultTimeoutSeconds != nil {
		return nil, Invalidf("超时由任务声明，不能修改")
	}
	if in.ExecutorCronPriority != nil {
		p.ExecutorCronPriority = in.ExecutorCronPriority
		changed = true
		meta = true
	}
	if in.DirectoryID != nil {
		dir := strings.TrimSpace(*in.DirectoryID)
		if err := NewDirectories(s.store).AssignJobDirectory(ctx, serviceID, dir); err != nil {
			return nil, err
		}
		p.SetDirectory = true
		changed = true
		if dir == "" {
			p.DirectoryID = nil
		} else {
			p.DirectoryID = &dir
		}
	}
	if !changed || !meta {
		p.BumpMetadataVersion = false
	}
	j, err := s.store.PatchJob(ctx, serviceID, id, p)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if prevEnabled != nil && *prevEnabled != j.Enabled {
		s.syncJobTriggers(ctx, j)
	}
	v := j.View()
	s.fillOneJobPath(ctx, &v)
	return &v, nil
}

func (s *Jobs) syncJobTriggers(ctx context.Context, j *model.Job) {
	if s == nil || j == nil {
		return
	}
	if j.Enabled && j.Status == model.JobStatusActive {
		if s.schedules != nil {
			s.schedules.ResumeJobTriggers(ctx, j.ID)
		}
		return
	}
	if s.schedules != nil {
		s.schedules.PauseJobTriggers(ctx, j.ID)
	}
	if s.executions != nil {
		s.executions.CancelQueuedForJob(ctx, j.ID)
	}
}

func (s *Jobs) fillOneJobPath(ctx context.Context, v *model.JobView) {
	if v == nil {
		return
	}
	rows := []model.JobView{*v}
	if err := s.fillJobPaths(ctx, rows); err != nil {
		return
	}
	v.DirectoryPath = rows[0].DirectoryPath
}

func (s *Jobs) fillJobPaths(ctx context.Context, list []model.JobView) error {
	ids := make([]string, 0, len(list))
	seen := map[string]struct{}{}
	for i := range list {
		if _, ok := seen[list[i].ServiceID]; ok {
			continue
		}
		seen[list[i].ServiceID] = struct{}{}
		ids = append(ids, list[i].ServiceID)
	}
	dirs, err := s.store.ListJobDirectoriesByServices(ctx, ids)
	if err != nil {
		return err
	}
	paths := model.DirectoryPaths(dirs)
	for i := range list {
		if list[i].DirectoryID != nil {
			list[i].DirectoryPath = paths[*list[i].DirectoryID]
		}
	}
	return nil
}

type DeleteJobResult struct {
	Hard bool           `json:"hard"`
	Job  *model.JobView `json:"job,omitempty"`
}

func (s *Jobs) Delete(ctx context.Context, serviceID, id string, hard bool) (*DeleteJobResult, error) {
	cur, err := s.store.GetJob(ctx, serviceID, id)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !hard {
		if cur.Status == model.JobStatusDisabled {
			v := cur.View()
			return &DeleteJobResult{Hard: false, Job: &v}, nil
		}
		j, err := s.store.SoftDisableJob(ctx, serviceID, id)
		if errors.Is(err, mysql.ErrNotFound) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		s.syncJobTriggers(ctx, j)
		v := j.View()
		return &DeleteJobResult{Hard: false, Job: &v}, nil
	}
	online, err := s.store.ListOnlineExecutorsForJob(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(online) > 0 {
		names := make([]string, 0, len(online))
		for _, item := range online {
			if item.InstanceKey != "" {
				names = append(names, item.InstanceKey)
			} else {
				names = append(names, item.ID)
			}
		}
		return nil, Conflictf("有在线执行器仍注册了该任务，不能删除：%s", strings.Join(names, "、"))
	}
	if err := s.store.DeleteJob(ctx, serviceID, id); err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &DeleteJobResult{Hard: true}, nil
}
