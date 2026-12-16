package service

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
	"github.com/GlassJob/job-center/internal/pkg/idgen"
	"github.com/GlassJob/job-center/internal/repository/mysql"
)

var serviceCodeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

type Services struct {
	store      *mysql.Store
	schedules  *Schedules
	executions *Executions
}

func NewServices(store *mysql.Store) *Services {
	return &Services{store: store}
}

func (s *Services) SetSchedules(schedules *Schedules) {
	s.schedules = schedules
}

func (s *Services) SetExecutions(executions *Executions) {
	s.executions = executions
}

type CreateServiceInput struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	DirectoryID *string `json:"directory_id"`
}

func (s *Services) CreateService(ctx context.Context, in CreateServiceInput) (*model.Service, error) {
	code := strings.TrimSpace(in.Code)
	name := strings.TrimSpace(in.Name)
	if !serviceCodeRe.MatchString(code) {
		return nil, Invalidf("编码")
	}
	if name == "" || len(name) > 128 {
		return nil, Invalidf("名称")
	}
	if len(in.Description) > 1000 {
		return nil, Invalidf("描述")
	}
	var directoryID *string
	if in.DirectoryID != nil && strings.TrimSpace(*in.DirectoryID) != "" {
		id := strings.TrimSpace(*in.DirectoryID)
		if err := NewDirectories(s.store).AssignServiceDirectory(ctx, id); err != nil {
			return nil, err
		}
		directoryID = &id
	}
	svc := &model.Service{
		ID:          idgen.New(),
		Code:        code,
		Name:        name,
		Description: strings.TrimSpace(in.Description),
		DirectoryID: directoryID,
		Status:      model.ServiceStatusActive,
	}
	if err := s.store.CreateService(ctx, svc); err != nil {
		if errors.Is(err, mysql.ErrConflict) {
			return nil, ErrConflict
		}
		return nil, err
	}
	got, err := s.store.GetService(ctx, svc.ID)
	if err != nil {
		return nil, err
	}
	s.fillServicePath(ctx, got)
	return got, nil
}

func (s *Services) GetService(ctx context.Context, id string) (*model.ServiceDetail, error) {
	d, err := s.store.GetServiceDetail(ctx, id)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.fillServicePath(ctx, &d.Service)
	return d, nil
}

func (s *Services) ListServices(ctx context.Context, keyword string, directory *string, page, limit int) ([]model.ServiceDetail, int64, error) {
	list, total, err := s.store.ListServices(ctx, keyword, directory, page, limit, clientacl.FilterFrom(ctx))
	if err != nil {
		return nil, 0, err
	}
	s.fillServicePaths(ctx, list)
	return list, total, nil
}

type PatchServiceInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Status      *string `json:"status"`
	DirectoryID *string `json:"directory_id"`
}

func (s *Services) PatchService(ctx context.Context, id string, in PatchServiceInput) (*model.Service, error) {
	var prevStatus string
	if in.Status != nil {
		cur, err := s.store.GetService(ctx, id)
		if errors.Is(err, mysql.ErrNotFound) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		prevStatus = cur.Status
	}
	p := mysql.ServicePatch{}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 128 {
			return nil, Invalidf("名称")
		}
		p.Name = &n
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if len(d) > 1000 {
			return nil, Invalidf("描述")
		}
		p.Description = &d
	}
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if st != model.ServiceStatusActive && st != model.ServiceStatusDisabled {
			return nil, Invalidf("状态")
		}
		p.Status = &st
	}
	if in.DirectoryID != nil {
		id := strings.TrimSpace(*in.DirectoryID)
		if err := NewDirectories(s.store).AssignServiceDirectory(ctx, id); err != nil {
			return nil, err
		}
		p.SetDirectory = true
		if id == "" {
			p.DirectoryID = nil
		} else {
			p.DirectoryID = &id
		}
	}
	svc, err := s.store.PatchService(ctx, id, p)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.fillServicePath(ctx, svc)
	if p.Status != nil && prevStatus != *p.Status {
		s.syncServiceTriggers(ctx, id, *p.Status)
	}
	return svc, nil
}

func (s *Services) syncServiceTriggers(ctx context.Context, id, status string) {
	if status == model.ServiceStatusDisabled {
		if s.schedules != nil {
			s.schedules.PauseServiceTriggers(ctx, id)
		}
		if s.executions != nil {
			s.executions.CancelQueuedForService(ctx, id)
		}
		return
	}
	if status == model.ServiceStatusActive && s.schedules != nil {
		s.schedules.ResumeServiceTriggers(ctx, id)
	}
}

func (s *Services) fillServicePath(ctx context.Context, svc *model.Service) {
	if svc == nil || svc.DirectoryID == nil || *svc.DirectoryID == "" {
		return
	}
	dirs, err := s.store.ListServiceDirectories(ctx)
	if err != nil {
		return
	}
	svc.DirectoryPath = model.DirectoryPaths(dirs)[*svc.DirectoryID]
}

func (s *Services) fillServicePaths(ctx context.Context, list []model.ServiceDetail) {
	if len(list) == 0 {
		return
	}
	dirs, err := s.store.ListServiceDirectories(ctx)
	if err != nil {
		return
	}
	paths := model.DirectoryPaths(dirs)
	for i := range list {
		if list[i].DirectoryID != nil {
			list[i].DirectoryPath = paths[*list[i].DirectoryID]
		}
	}
}

type DeleteServiceResult struct {
	Hard    bool           `json:"hard"`
	Service *model.Service `json:"service,omitempty"`
}

// DeleteService 默认软删（DISABLED）；hard=true 时物理删除（无依赖才可）。
func (s *Services) DeleteService(ctx context.Context, id string, hard bool) (*DeleteServiceResult, error) {
	cur, err := s.store.GetService(ctx, id)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !hard {
		if cur.Status == model.ServiceStatusDisabled {
			return &DeleteServiceResult{Hard: false, Service: cur}, nil
		}
		st := model.ServiceStatusDisabled
		svc, err := s.store.PatchService(ctx, id, mysql.ServicePatch{Status: &st})
		if errors.Is(err, mysql.ErrNotFound) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		s.syncServiceTriggers(ctx, id, model.ServiceStatusDisabled)
		return &DeleteServiceResult{Hard: false, Service: svc}, nil
	}
	jobs, instances, credentials, deployments, err := s.store.CountServiceDependents(ctx, id)
	if err != nil {
		return nil, err
	}
	if jobs+instances+credentials+deployments > 0 {
		return nil, Conflictf("服务仍有依赖资源（jobs=%d credentials=%d instances=%d deployments=%d）",
			jobs, credentials, instances, deployments)
	}
	if err := s.store.DeleteService(ctx, id); err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &DeleteServiceResult{Hard: true}, nil
}
