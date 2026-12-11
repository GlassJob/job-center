package mysql

import (
	"context"
	"errors"
	"strings"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
	"gorm.io/gorm"
)

var ErrNotFound = errors.New("not found")
var ErrConflict = errors.New("conflict")

func (s *Store) CreateService(ctx context.Context, svc *model.Service) error {
	err := s.db.WithContext(ctx).Create(svc).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return ErrConflict
	}
	return err
}

func (s *Store) GetService(ctx context.Context, id string) (*model.Service, error) {
	var svc model.Service
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&svc).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &svc, nil
}

const serviceDetailSelect = `
		SELECT s.id, s.code, s.name, COALESCE(s.description,'') AS description, s.directory_id, s.status, s.created_at, s.updated_at,
			(SELECT COUNT(*) FROM jobs WHERE service_id = s.id) AS job_count,
			(SELECT COUNT(*) FROM instances WHERE service_id = s.id) AS instance_count,
			(SELECT COUNT(*) FROM instances WHERE service_id = s.id AND status = 'ONLINE') AS online_instance_count,
			(SELECT COUNT(*) FROM service_credentials WHERE service_id = s.id) AS credential_count
		FROM services s`

// GetServiceDetail 带子查询计数；用 Raw 保留复杂 SQL 能力。
func (s *Store) GetServiceDetail(ctx context.Context, id string) (*model.ServiceDetail, error) {
	var d model.ServiceDetail
	tx := s.db.WithContext(ctx).Raw(serviceDetailSelect+` WHERE s.id = ?`, id).Scan(&d)
	if tx.Error != nil {
		return nil, tx.Error
	}
	if tx.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	if err := s.fillServiceInstanceSummary(ctx, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *Store) fillServiceInstanceSummary(ctx context.Context, d *model.ServiceDetail) error {
	type statusCount struct {
		Status string `gorm:"column:status"`
		Cnt    int64  `gorm:"column:cnt"`
	}
	var rows []statusCount
	if err := s.db.WithContext(ctx).Model(&model.Instance{}).
		Select("status, COUNT(*) AS cnt").
		Where("service_id = ?", d.ID).
		Group("status").
		Scan(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		applyInstanceStatusCount(&d.InstanceCounts, r.Status, r.Cnt)
	}
	if err := s.db.WithContext(ctx).Raw(`
		SELECT i.id, i.instance_key, i.status, i.last_heartbeat_at,
			i.service_id, COALESCE(svc.code,'') AS service_code, COALESCE(svc.name,'') AS service_name
		FROM instances i
		LEFT JOIN services svc ON svc.id = i.service_id
		WHERE i.service_id = ? AND i.status <> ?
		ORDER BY i.updated_at DESC
		LIMIT 8`, d.ID, model.InstanceStatusOnline).Scan(&d.UnhealthyInstances).Error; err != nil {
		return err
	}
	if d.UnhealthyInstances == nil {
		d.UnhealthyInstances = []model.OverviewUnhealthyInstance{}
	}
	return nil
}

func (s *Store) ListServices(ctx context.Context, keyword string, directory *string, page, limit int, acl clientacl.Filter) ([]model.ServiceDetail, int64, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	countQ := s.db.WithContext(ctx).Model(&model.Service{})
	countQ = clientacl.ApplyServiceScope(countQ, "id", acl)
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := likePat(kw)
		countQ = countQ.Where(asUTF8("code")+" LIKE ? OR name LIKE ?", like, like)
	}
	if directory != nil {
		if strings.TrimSpace(*directory) == "" {
			countQ = countQ.Where("directory_id IS NULL")
		} else {
			countQ = countQ.Where("directory_id = ?", strings.TrimSpace(*directory))
		}
	}
	var total int64
	if err := countQ.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	sql := serviceDetailSelect
	args := []any{}
	var wheres []string
	if acl.Restricted {
		if len(acl.ServiceIDs) == 0 {
			wheres = append(wheres, `1 = 0`)
		} else {
			wheres = append(wheres, `s.id IN ?`)
			args = append(args, acl.ServiceIDs)
		}
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := likePat(kw)
		wheres = append(wheres, `(`+asUTF8("s.code")+` LIKE ? OR s.name LIKE ?)`)
		args = append(args, like, like)
	}
	if directory != nil {
		if strings.TrimSpace(*directory) == "" {
			wheres = append(wheres, `s.directory_id IS NULL`)
		} else {
			wheres = append(wheres, `s.directory_id = ?`)
			args = append(args, strings.TrimSpace(*directory))
		}
	}
	if len(wheres) > 0 {
		sql += ` WHERE ` + strings.Join(wheres, ` AND `)
	}
	sql += ` ORDER BY s.created_at DESC LIMIT ? OFFSET ?`
	args = append(args, limit, (page-1)*limit)

	var list []model.ServiceDetail
	if err := s.db.WithContext(ctx).Raw(sql, args...).Scan(&list).Error; err != nil {
		return nil, 0, err
	}
	if list == nil {
		list = []model.ServiceDetail{}
	}
	if err := s.fillServiceInstanceCounts(ctx, list); err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

func applyInstanceStatusCount(c *model.OverviewInstanceCounts, status string, n int64) {
	switch status {
	case model.InstanceStatusRegistering:
		c.Registering = n
	case model.InstanceStatusOnline:
		c.Online = n
	case model.InstanceStatusSuspect:
		c.Suspect = n
	case model.InstanceStatusOffline:
		c.Offline = n
	case model.InstanceStatusDraining:
		c.Draining = n
	}
}

func (s *Store) fillServiceInstanceCounts(ctx context.Context, list []model.ServiceDetail) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]string, len(list))
	index := make(map[string]int, len(list))
	for i := range list {
		ids[i] = list[i].ID
		index[list[i].ID] = i
	}
	type row struct {
		ServiceID string `gorm:"column:service_id"`
		Status    string `gorm:"column:status"`
		Cnt       int64  `gorm:"column:cnt"`
	}
	var rows []row
	if err := s.db.WithContext(ctx).Model(&model.Instance{}).
		Select("service_id, status, COUNT(*) AS cnt").
		Where("service_id IN ?", ids).
		Group("service_id, status").
		Scan(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		i, ok := index[r.ServiceID]
		if !ok {
			continue
		}
		applyInstanceStatusCount(&list[i].InstanceCounts, r.Status, r.Cnt)
	}
	return nil
}

type ServicePatch struct {
	Name         *string
	Description  *string
	Status       *string
	DirectoryID  *string
	SetDirectory bool
}

func (s *Store) PatchService(ctx context.Context, id string, p ServicePatch) (*model.Service, error) {
	updates := map[string]any{}
	if p.Name != nil {
		updates["name"] = *p.Name
	}
	if p.Description != nil {
		if *p.Description == "" {
			updates["description"] = nil
		} else {
			updates["description"] = *p.Description
		}
	}
	if p.Status != nil {
		updates["status"] = *p.Status
	}
	if p.SetDirectory {
		if p.DirectoryID == nil || strings.TrimSpace(*p.DirectoryID) == "" {
			updates["directory_id"] = nil
		} else {
			updates["directory_id"] = strings.TrimSpace(*p.DirectoryID)
		}
	}
	if len(updates) == 0 {
		return s.GetService(ctx, id)
	}
	res := s.db.WithContext(ctx).Model(&model.Service{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := s.GetService(ctx, id); err != nil {
			return nil, err
		}
	}
	return s.GetService(ctx, id)
}

func (s *Store) CountServiceDependents(ctx context.Context, id string) (jobs, instances, credentials, deployments int64, err error) {
	type row struct {
		Jobs        int64 `gorm:"column:jobs"`
		Instances   int64 `gorm:"column:instances"`
		Credentials int64 `gorm:"column:credentials"`
		Deployments int64 `gorm:"column:deployments"`
	}
	var r row
	err = s.db.WithContext(ctx).Raw(`
		SELECT
			(SELECT COUNT(*) FROM jobs WHERE service_id = ?) AS jobs,
			(SELECT COUNT(*) FROM instances WHERE service_id = ?) AS instances,
			(SELECT COUNT(*) FROM service_credentials WHERE service_id = ?) AS credentials,
			(SELECT COUNT(*) FROM deployments WHERE service_id = ?) AS deployments
	`, id, id, id, id).Scan(&r).Error
	if err != nil {
		return 0, 0, 0, 0, err
	}
	return r.Jobs, r.Instances, r.Credentials, r.Deployments, nil
}

func (s *Store) DeleteService(ctx context.Context, id string) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&model.Service{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
