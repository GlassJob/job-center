package service

import (
	"context"
	"errors"
	"strings"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/idgen"
	"github.com/GlassJob/job-center/internal/repository/mysql"
)

const maxDirectoryDepth = 16

type Directories struct {
	store *mysql.Store
}

func NewDirectories(store *mysql.Store) *Directories {
	return &Directories{store: store}
}

type CreateDirectoryInput struct {
	Name     string  `json:"name"`
	ParentID *string `json:"parent_id"`
}

type PatchDirectoryInput struct {
	Name     *string `json:"name"`
	ParentID *string `json:"parent_id"`
}

func (s *Directories) ListService(ctx context.Context) ([]model.Directory, error) {
	list, err := s.store.ListServiceDirectories(ctx)
	if err != nil {
		return nil, err
	}
	return withPaths(list), nil
}

func (s *Directories) ListJobs(ctx context.Context, serviceID string) ([]model.Directory, error) {
	if _, err := s.store.GetService(ctx, serviceID); errors.Is(err, mysql.ErrNotFound) {
		return nil, NotFoundf("服务")
	} else if err != nil {
		return nil, err
	}
	list, err := s.store.ListJobDirectories(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	return withPaths(list), nil
}

func (s *Directories) CreateService(ctx context.Context, in CreateDirectoryInput) (*model.Directory, error) {
	name, parent, err := s.prepare(ctx, nil, in.Name, in.ParentID, false)
	if err != nil {
		return nil, err
	}
	d := &model.Directory{ID: idgen.New(), Name: name, ParentID: parent}
	fillDirectoryKeys(d)
	if err := s.store.CreateDirectory(ctx, d); err != nil {
		if errors.Is(err, mysql.ErrConflict) {
			return nil, Conflictf("同级目录名称已存在")
		}
		return nil, err
	}
	return s.withPath(ctx, d)
}

func (s *Directories) CreateJob(ctx context.Context, serviceID string, in CreateDirectoryInput) (*model.Directory, error) {
	if _, err := s.store.GetService(ctx, serviceID); errors.Is(err, mysql.ErrNotFound) {
		return nil, NotFoundf("服务")
	} else if err != nil {
		return nil, err
	}
	name, parent, err := s.prepare(ctx, &serviceID, in.Name, in.ParentID, false)
	if err != nil {
		return nil, err
	}
	sid := serviceID
	d := &model.Directory{ID: idgen.New(), Name: name, ParentID: parent, ServiceID: &sid}
	fillDirectoryKeys(d)
	if err := s.store.CreateDirectory(ctx, d); err != nil {
		if errors.Is(err, mysql.ErrConflict) {
			return nil, Conflictf("同级目录名称已存在")
		}
		return nil, err
	}
	return s.withPath(ctx, d)
}

func (s *Directories) Patch(ctx context.Context, id string, in PatchDirectoryInput) (*model.Directory, error) {
	cur, err := s.store.GetDirectory(ctx, id)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := mysql.DirectoryPatch{}
	if in.Name != nil {
		name, err := cleanDirectoryName(*in.Name)
		if err != nil {
			return nil, err
		}
		p.Name = &name
	}
	if in.ParentID != nil {
		parent := strings.TrimSpace(*in.ParentID)
		if parent == "" {
			p.ClearParent = true
		} else {
			if _, _, err := s.prepare(ctx, cur.ServiceID, cur.Name, &parent, true); err != nil {
				return nil, err
			}
			if err := s.rejectCycle(ctx, cur, parent); err != nil {
				return nil, err
			}
			p.ParentID = &parent
		}
	}
	out, err := s.store.PatchDirectory(ctx, id, p)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, ErrNotFound
	}
	if errors.Is(err, mysql.ErrConflict) {
		return nil, Conflictf("同级目录名称已存在")
	}
	if err != nil {
		return nil, err
	}
	return s.withPath(ctx, out)
}

func (s *Directories) Delete(ctx context.Context, id string) error {
	if _, err := s.store.GetDirectory(ctx, id); errors.Is(err, mysql.ErrNotFound) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	children, err := s.store.DirectoryChildCount(ctx, id)
	if err != nil {
		return err
	}
	services, err := s.store.DirectoryServiceCount(ctx, id)
	if err != nil {
		return err
	}
	jobs, err := s.store.DirectoryJobCount(ctx, id)
	if err != nil {
		return err
	}
	if children+services+jobs > 0 {
		return Conflictf("目录不为空")
	}
	if err := s.store.DeleteDirectory(ctx, id); errors.Is(err, mysql.ErrNotFound) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return nil
}

// AssignServiceDirectory 确认目录是服务目录。空字符串表示未归类。
func (s *Directories) AssignServiceDirectory(ctx context.Context, directoryID string) error {
	directoryID = strings.TrimSpace(directoryID)
	if directoryID == "" {
		return nil
	}
	d, err := s.store.GetDirectory(ctx, directoryID)
	if errors.Is(err, mysql.ErrNotFound) {
		return NotFoundf("目录")
	}
	if err != nil {
		return err
	}
	if d.ServiceID != nil {
		return Invalidf("不是服务目录")
	}
	return nil
}

// AssignJobDirectory 确认目录属于该服务。空字符串表示未归类。
func (s *Directories) AssignJobDirectory(ctx context.Context, serviceID, directoryID string) error {
	directoryID = strings.TrimSpace(directoryID)
	if directoryID == "" {
		return nil
	}
	d, err := s.store.GetDirectory(ctx, directoryID)
	if errors.Is(err, mysql.ErrNotFound) {
		return NotFoundf("目录")
	}
	if err != nil {
		return err
	}
	if d.ServiceID == nil || *d.ServiceID != serviceID {
		return Invalidf("目录不属于该服务")
	}
	return nil
}

func (s *Directories) prepare(ctx context.Context, serviceID *string, name string, parentID *string, moving bool) (string, *string, error) {
	cleaned := name
	var err error
	if !moving {
		cleaned, err = cleanDirectoryName(name)
		if err != nil {
			return "", nil, err
		}
	}
	var parent *string
	if parentID != nil && strings.TrimSpace(*parentID) != "" {
		pid := strings.TrimSpace(*parentID)
		d, err := s.store.GetDirectory(ctx, pid)
		if errors.Is(err, mysql.ErrNotFound) {
			return "", nil, NotFoundf("父目录")
		}
		if err != nil {
			return "", nil, err
		}
		if !sameDirectoryScope(d.ServiceID, serviceID) {
			return "", nil, Invalidf("父目录类型不一致")
		}
		if err := s.rejectDepth(ctx, d); err != nil {
			return "", nil, err
		}
		parent = &pid
	}
	return cleaned, parent, nil
}

func (s *Directories) rejectDepth(ctx context.Context, parent *model.Directory) error {
	depth := 1
	cur := parent
	seen := map[string]struct{}{}
	for cur != nil && cur.ParentID != nil && *cur.ParentID != "" {
		if _, ok := seen[cur.ID]; ok {
			return Invalidf("目录层级")
		}
		seen[cur.ID] = struct{}{}
		depth++
		if depth >= maxDirectoryDepth {
			return Invalidf("目录层级")
		}
		next, err := s.store.GetDirectory(ctx, *cur.ParentID)
		if err != nil {
			return err
		}
		cur = next
	}
	return nil
}

func (s *Directories) rejectCycle(ctx context.Context, cur *model.Directory, parentID string) error {
	if parentID == cur.ID {
		return Invalidf("不能把目录移动到自身")
	}
	seen := map[string]struct{}{cur.ID: {}}
	id := parentID
	for id != "" {
		if _, ok := seen[id]; ok {
			return Invalidf("不能把目录移动到自己的子目录")
		}
		seen[id] = struct{}{}
		d, err := s.store.GetDirectory(ctx, id)
		if errors.Is(err, mysql.ErrNotFound) {
			return NotFoundf("父目录")
		}
		if err != nil {
			return err
		}
		if d.ParentID == nil {
			return nil
		}
		id = *d.ParentID
	}
	return nil
}

func (s *Directories) withPath(ctx context.Context, d *model.Directory) (*model.Directory, error) {
	var list []model.Directory
	var err error
	if d.ServiceID == nil {
		list, err = s.store.ListServiceDirectories(ctx)
	} else {
		list, err = s.store.ListJobDirectories(ctx, *d.ServiceID)
	}
	if err != nil {
		return nil, err
	}
	paths := model.DirectoryPaths(list)
	d.Path = paths[d.ID]
	return d, nil
}

func withPaths(list []model.Directory) []model.Directory {
	paths := model.DirectoryPaths(list)
	for i := range list {
		list[i].Path = paths[list[i].ID]
	}
	return list
}

func fillDirectoryKeys(d *model.Directory) {
	d.ScopeKey = ""
	d.ParentKey = ""
	if d.ServiceID != nil {
		d.ScopeKey = *d.ServiceID
	}
	if d.ParentID != nil {
		d.ParentKey = *d.ParentID
	}
}

func cleanDirectoryName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 || strings.Contains(name, "/") || strings.Contains(name, `\`) {
		return "", Invalidf("目录名称")
	}
	return name, nil
}

func sameDirectoryScope(a, b *string) bool {
	if a == nil || *a == "" {
		return b == nil || *b == ""
	}
	return b != nil && *a == *b
}
