package mysql

import (
	"context"
	"errors"
	"strings"

	"github.com/GlassJob/job-center/internal/model"
	"gorm.io/gorm"
)

func (s *Store) ListServiceDirectories(ctx context.Context) ([]model.Directory, error) {
	var list []model.Directory
	err := s.db.WithContext(ctx).Where("service_id IS NULL").Order("name ASC").Find(&list).Error
	if list == nil {
		list = []model.Directory{}
	}
	return list, err
}

func (s *Store) ListJobDirectories(ctx context.Context, serviceID string) ([]model.Directory, error) {
	var list []model.Directory
	err := s.db.WithContext(ctx).Where("service_id = ?", serviceID).Order("name ASC").Find(&list).Error
	if list == nil {
		list = []model.Directory{}
	}
	return list, err
}

func (s *Store) ListJobDirectoriesByServices(ctx context.Context, serviceIDs []string) ([]model.Directory, error) {
	if len(serviceIDs) == 0 {
		return []model.Directory{}, nil
	}
	var list []model.Directory
	err := s.db.WithContext(ctx).Where("service_id IN ?", serviceIDs).Find(&list).Error
	if list == nil {
		list = []model.Directory{}
	}
	return list, err
}

func (s *Store) GetDirectory(ctx context.Context, id string) (*model.Directory, error) {
	var d model.Directory
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *Store) CreateDirectory(ctx context.Context, d *model.Directory) error {
	err := s.db.WithContext(ctx).Create(d).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return ErrConflict
	}
	return err
}

type DirectoryPatch struct {
	Name        *string
	ParentID    *string
	ClearParent bool
}

func (s *Store) PatchDirectory(ctx context.Context, id string, p DirectoryPatch) (*model.Directory, error) {
	updates := map[string]any{}
	if p.Name != nil {
		updates["name"] = *p.Name
	}
	if p.ClearParent {
		updates["parent_id"] = nil
		updates["parent_key"] = ""
	} else if p.ParentID != nil {
		updates["parent_id"] = *p.ParentID
		updates["parent_key"] = strings.TrimSpace(*p.ParentID)
	}
	if len(updates) == 0 {
		return s.GetDirectory(ctx, id)
	}
	res := s.db.WithContext(ctx).Model(&model.Directory{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		if errors.Is(res.Error, gorm.ErrDuplicatedKey) {
			return nil, ErrConflict
		}
		return nil, res.Error
	}
	return s.GetDirectory(ctx, id)
}

func (s *Store) DirectoryChildCount(ctx context.Context, id string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&model.Directory{}).Where("parent_id = ?", id).Count(&n).Error
	return n, err
}

func (s *Store) DirectoryServiceCount(ctx context.Context, id string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&model.Service{}).Where("directory_id = ?", id).Count(&n).Error
	return n, err
}

func (s *Store) DirectoryJobCount(ctx context.Context, id string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&model.Job{}).Where("directory_id = ?", id).Count(&n).Error
	return n, err
}

func (s *Store) DeleteDirectory(ctx context.Context, id string) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&model.Directory{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
