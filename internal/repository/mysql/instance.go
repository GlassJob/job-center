package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
	"github.com/GlassJob/job-center/internal/pkg/idgen"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type CredentialAuthRow struct {
	model.Credential
	ServiceCode   string `gorm:"column:service_code"` // 查询别名，对应 services.code
	ServiceStatus string `gorm:"column:service_status"`
}

func (s *Store) GetCredentialForAuth(ctx context.Context, credentialID string) (*CredentialAuthRow, error) {
	var row CredentialAuthRow
	err := s.db.WithContext(ctx).Table("service_credentials AS c").
		Select("c.*, svc.code AS service_code, svc.status AS service_status").
		Joins("INNER JOIN services AS svc ON svc.id = c.service_id").
		Where("c.id = ?", credentialID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Store) TouchCredentialUsed(ctx context.Context, id, ip string) {
	_ = s.db.WithContext(ctx).Model(&model.Credential{}).Where("id = ?", id).Updates(map[string]any{
		"last_used_at": time.Now().UTC(),
		"last_used_ip": ip,
	}).Error
}

func (s *Store) GetServiceByCode(ctx context.Context, code string) (*model.Service, error) {
	var svc model.Service
	err := s.db.WithContext(ctx).Where("code = ?", code).First(&svc).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &svc, nil
}

func (s *Store) GetInstanceByKey(ctx context.Context, instanceKey string) (*model.Instance, error) {
	var inst model.Instance
	err := s.db.WithContext(ctx).Where("instance_key = ?", instanceKey).First(&inst).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &inst, nil
}

func (s *Store) GetInstance(ctx context.Context, id string) (*model.Instance, error) {
	var inst model.Instance
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&inst).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &inst, nil
}

func (s *Store) GetInstanceInService(ctx context.Context, serviceID, id string) (*model.Instance, error) {
	var inst model.Instance
	err := s.db.WithContext(ctx).Where("id = ? AND service_id = ?", id, serviceID).First(&inst).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &inst, nil
}

// InstanceListRow 实例列表（可带服务展示字段）。
type InstanceListRow struct {
	model.Instance
	ServiceCode string `gorm:"column:service_code"`
	ServiceName string `gorm:"column:service_name"`
}

func (s *Store) ListInstances(ctx context.Context, serviceID, keyword, status string, page, limit int, acl clientacl.Filter) ([]InstanceListRow, int64, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	countQ := s.db.WithContext(ctx).Table("instances AS i")
	if sid := strings.TrimSpace(serviceID); sid != "" {
		countQ = countQ.Where("i.service_id = ?", sid)
	}
	countQ = clientacl.ApplyServiceScope(countQ, "i.service_id", acl)
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := likePat(kw)
		countQ = countQ.Where(
			asUTF8("i.id")+" LIKE ? OR "+asUTF8("i.instance_key")+" LIKE ? OR i.hostname LIKE ? OR "+asUTF8("i.ip_address")+" LIKE ? OR EXISTS (SELECT 1 FROM services s WHERE s.id = i.service_id AND ("+asUTF8("s.code")+" LIKE ? OR s.name LIKE ?))",
			like, like, like, like, like, like,
		)
	}
	if st := strings.TrimSpace(status); st != "" {
		countQ = countQ.Where("i.status = ?", st)
	}
	var total int64
	if err := countQ.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	q := s.db.WithContext(ctx).Table("instances AS i").
		Select("i.*, COALESCE(s.code,'') AS service_code, COALESCE(s.name,'') AS service_name").
		Joins("LEFT JOIN services AS s ON s.id = i.service_id")
	if sid := strings.TrimSpace(serviceID); sid != "" {
		q = q.Where("i.service_id = ?", sid)
	}
	q = clientacl.ApplyServiceScope(q, "i.service_id", acl)
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := likePat(kw)
		q = q.Where(
			asUTF8("i.id")+" LIKE ? OR "+asUTF8("i.instance_key")+" LIKE ? OR i.hostname LIKE ? OR "+asUTF8("i.ip_address")+" LIKE ? OR "+asUTF8("s.code")+" LIKE ? OR s.name LIKE ?",
			like, like, like, like, like, like,
		)
	}
	if st := strings.TrimSpace(status); st != "" {
		q = q.Where("i.status = ?", st)
	}
	var list []InstanceListRow
	err := q.Order("i.last_heartbeat_at DESC, i.created_at DESC").
		Limit(limit).Offset((page - 1) * limit).
		Scan(&list).Error
	if list == nil {
		list = []InstanceListRow{}
	}
	return list, total, err
}

func (s *Store) ListInstanceJobViews(ctx context.Context, instanceID string) ([]model.InstanceJobView, error) {
	var rows []model.InstanceJobView
	err := s.db.WithContext(ctx).Table("instance_jobs AS ij").
		Select("ij.job_id, j.code AS job_code, COALESCE(j.name,'') AS job_name, ij.handler_version, ij.max_concurrency, ij.declared_cron, ij.declared_timezone, ij.declared_data_scope, ij.declared_compensation, ij.declared_cancellable, ij.declared_timeout_seconds, ij.registered_at").
		Joins("LEFT JOIN jobs AS j ON j.id = ij.job_id").
		Where("ij.instance_id = ?", instanceID).
		Order("j.code ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []model.InstanceJobView{}
	}
	return rows, nil
}

type RegisterInstanceInput struct {
	ServiceID       string
	InstanceKey     string
	SessionID       string
	Environment     string
	Hostname        string
	IPAddress       string
	ReportedIP      string
	PID             *uint
	Language        string
	RuntimeVersion  string
	SDKVersion      string
	ProtocolVersion string
	AppVersion      string
	GitCommit       string
	BuildTime       *time.Time
	StartedAt       time.Time
	Status          string
	MaxConcurrency  uint
	GatewayNodeID   string
	Metadata        map[string]any
}

// UpsertInstanceOnRegister 按 instance_key 插入或更新；每次注册 session_epoch+1。
func (s *Store) UpsertInstanceOnRegister(ctx context.Context, in RegisterInstanceInput) (*model.Instance, error) {
	now := time.Now().UTC()
	var out *model.Instance
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing model.Instance
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("instance_key = ?", in.InstanceKey).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			inst := model.Instance{
				ID:              idgen.New(),
				ServiceID:       in.ServiceID,
				InstanceKey:     in.InstanceKey,
				SessionID:       in.SessionID,
				SessionEpoch:    1,
				Environment:     in.Environment,
				Hostname:        in.Hostname,
				IPAddress:       in.IPAddress,
				ReportedIP:      in.ReportedIP,
				PID:             in.PID,
				Language:        in.Language,
				RuntimeVersion:  in.RuntimeVersion,
				SDKVersion:      in.SDKVersion,
				ProtocolVersion: in.ProtocolVersion,
				AppVersion:      in.AppVersion,
				GitCommit:       in.GitCommit,
				BuildTime:       in.BuildTime,
				StartedAt:       in.StartedAt,
				RegisteredAt:    now,
				ConnectedAt:     &now,
				LastHeartbeatAt: &now,
				Status:          in.Status,
				MaxConcurrency:  in.MaxConcurrency,
				RunningCount:    0,
				GatewayNodeID:   in.GatewayNodeID,
				Metadata:        in.Metadata,
			}
			if err := tx.Create(&inst).Error; err != nil {
				return err
			}
			out = &inst
			return nil
		}
		if err != nil {
			return err
		}
		if existing.ServiceID != in.ServiceID {
			return ErrConflict
		}
		status := in.Status
		if existing.Status == model.InstanceStatusDraining {
			status = model.InstanceStatusDraining
		}
		updates := map[string]any{
			"session_id":        in.SessionID,
			"session_epoch":     gorm.Expr("session_epoch + 1"),
			"environment":       in.Environment,
			"hostname":          in.Hostname,
			"ip_address":        in.IPAddress,
			"reported_ip":       in.ReportedIP,
			"pid":               in.PID,
			"language":          in.Language,
			"runtime_version":   in.RuntimeVersion,
			"sdk_version":       in.SDKVersion,
			"protocol_version":  in.ProtocolVersion,
			"app_version":       in.AppVersion,
			"git_commit":        in.GitCommit,
			"build_time":        in.BuildTime,
			"started_at":        in.StartedAt,
			"connected_at":      now,
			"disconnected_at":   nil,
			"last_heartbeat_at": now,
			"status":            status,
			"max_concurrency":   in.MaxConcurrency,
			"running_count":     0,
			"gateway_node_id":   in.GatewayNodeID,
		}
		if in.Metadata != nil {
			updates["metadata"] = in.Metadata
		}
		if err := tx.Model(&model.Instance{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
			return err
		}
		var refreshed model.Instance
		if err := tx.Where("id = ?", existing.ID).First(&refreshed).Error; err != nil {
			return err
		}
		out = &refreshed
		return nil
	})
	return out, err
}

// SetRegisterIssues 记下最近一次注册的拒绝与警告。issues 为空时清空，避免旧错误一直留在页面上。
func (s *Store) SetRegisterIssues(ctx context.Context, instanceID string, issues model.RegisterIssues) error {
	var value any
	if len(issues) == 0 {
		value = nil
	} else {
		raw, err := json.Marshal(issues)
		if err != nil {
			return err
		}
		value = string(raw)
	}
	return s.db.WithContext(ctx).Model(&model.Instance{}).Where("id = ?", instanceID).Update("register_issues", value).Error
}

func (s *Store) ReplaceInstanceJobs(ctx context.Context, instanceID string, jobs []model.InstanceJob) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("instance_id = ?", instanceID).Delete(&model.InstanceJob{}).Error; err != nil {
			return err
		}
		if len(jobs) == 0 {
			return nil
		}
		return tx.Create(&jobs).Error
	})
}

func (s *Store) HeartbeatInstance(ctx context.Context, instanceID string, sessionEpoch uint64, running uint, maxConcurrency *uint, draining bool) (string, error) {
	now := time.Now().UTC()
	updates := map[string]any{
		"last_heartbeat_at": now,
		"running_count":     running,
	}
	if maxConcurrency != nil && *maxConcurrency > 0 {
		updates["max_concurrency"] = *maxConcurrency
	}
	if draining {
		updates["status"] = model.InstanceStatusDraining
	} else {
		updates["status"] = model.InstanceStatusOnline
	}
	res := s.db.WithContext(ctx).Model(&model.Instance{}).
		Where("id = ? AND session_epoch = ? AND status IN ?", instanceID, sessionEpoch,
			[]string{model.InstanceStatusOnline, model.InstanceStatusDraining, model.InstanceStatusRegistering}).
		Updates(updates)
	if res.Error != nil {
		return "", res.Error
	}
	if res.RowsAffected == 0 {
		return "", ErrNotFound
	}
	inst, err := s.GetInstance(ctx, instanceID)
	if err != nil {
		return "", err
	}
	return inst.Status, nil
}

// UpdateInstanceRegistration 在既有 session_epoch 上更新注册元数据（不升 epoch）。
func (s *Store) UpdateInstanceRegistration(ctx context.Context, instanceID string, sessionEpoch uint64, in RegisterInstanceInput) (*model.Instance, error) {
	now := time.Now().UTC()
	updates := map[string]any{
		"environment":       in.Environment,
		"hostname":          in.Hostname,
		"ip_address":        in.IPAddress,
		"reported_ip":       in.ReportedIP,
		"pid":               in.PID,
		"language":          in.Language,
		"runtime_version":   in.RuntimeVersion,
		"sdk_version":       in.SDKVersion,
		"protocol_version":  in.ProtocolVersion,
		"app_version":       in.AppVersion,
		"git_commit":        in.GitCommit,
		"build_time":        in.BuildTime,
		"started_at":        in.StartedAt,
		"connected_at":      now,
		"disconnected_at":   nil,
		"last_heartbeat_at": now,
		"status":            in.Status,
		"max_concurrency":   in.MaxConcurrency,
		"gateway_node_id":   in.GatewayNodeID,
	}
	res := s.db.WithContext(ctx).Model(&model.Instance{}).
		Where("id = ? AND session_epoch = ?", instanceID, sessionEpoch).Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	return s.GetInstance(ctx, instanceID)
}

func (s *Store) MarkInstanceDisconnected(ctx context.Context, instanceID string, sessionEpoch uint64, status string) error {
	now := time.Now().UTC()
	res := s.db.WithContext(ctx).Model(&model.Instance{}).
		Where("id = ? AND session_epoch = ?", instanceID, sessionEpoch).
		Updates(map[string]any{
			"status":          status,
			"disconnected_at": now,
		})
	if res.Error != nil {
		return res.Error
	}
	return nil
}

func (s *Store) SetInstanceDraining(ctx context.Context, instanceID string, sessionEpoch uint64) error {
	now := time.Now().UTC()
	res := s.db.WithContext(ctx).Model(&model.Instance{}).
		Where("id = ? AND session_epoch = ?", instanceID, sessionEpoch).
		Updates(map[string]any{
			"status":            model.InstanceStatusDraining,
			"last_heartbeat_at": now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetJobByCode(ctx context.Context, serviceID, code string) (*model.Job, error) {
	var j model.Job
	err := s.db.WithContext(ctx).Where("service_id = ? AND code = ?", serviceID, code).First(&j).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

type RegisterJobMeta struct {
	Name                  string
	Description           string
	Language              string
	Handler               string
	HandlerVersion        string
	HandlerMajor          uint
	ParamsSchema          map[string]any
	SchemaHash            string
	DefaultTimeoutSeconds uint
}

// ApplyJobRegistration 写入/升级 Job，并维护 job_versions。upgradeContent=false 时仅 touch last_registered_at。
func (s *Store) ApplyJobRegistration(ctx context.Context, serviceID, code string, meta RegisterJobMeta, upgradeContent bool) (*model.Job, error) {
	now := time.Now().UTC()
	var out *model.Job
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing model.Job
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("service_id = ? AND code = ?", serviceID, code).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			j := model.Job{
				ID:                    idgen.New(),
				ServiceID:             serviceID,
				Code:                  code,
				Name:                  meta.Name,
				Description:           meta.Description,
				Enabled:               true,
				Language:              meta.Language,
				Handler:               meta.Handler,
				HandlerVersion:        meta.HandlerVersion,
				ParamsSchema:          meta.ParamsSchema,
				SchemaHash:            meta.SchemaHash,
				MetadataVersion:       1,
				IdempotencyMode:       model.IdempotencyModeUnknown,
				SupportsTimeout:       true,
				DefaultTimeoutSeconds: meta.DefaultTimeoutSeconds,
				Capabilities:          map[string]any{},
				Status:                model.JobStatusActive,
				ExecutorCronPriority:  true,
				FirstRegisteredAt:     &now,
				LastRegisteredAt:      &now,
			}
			if err := tx.Create(&j).Error; err != nil {
				return err
			}
			if err := upsertJobVersionTx(tx, j.ID, meta); err != nil {
				return err
			}
			out = &j
			return nil
		}
		if err != nil {
			return err
		}

		updates := map[string]any{
			"last_registered_at": now,
			"status":             model.JobStatusActive,
		}
		if existing.FirstRegisteredAt == nil {
			updates["first_registered_at"] = now
		}
		if upgradeContent {
			updates["name"] = meta.Name
			if meta.Description != "" {
				updates["description"] = meta.Description
			}
			updates["language"] = meta.Language
			if meta.Handler != "" {
				updates["handler"] = meta.Handler
			}
			updates["handler_version"] = meta.HandlerVersion
			if meta.ParamsSchema == nil {
				updates["params_schema"] = nil
			} else {
				raw, mErr := json.Marshal(meta.ParamsSchema)
				if mErr != nil {
					return mErr
				}
				updates["params_schema"] = raw
			}
			updates["schema_hash"] = meta.SchemaHash
			updates["metadata_version"] = gorm.Expr("metadata_version + 1")
		}
		if err := tx.Model(&model.Job{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
			return err
		}
		if upgradeContent {
			if err := upsertJobVersionTx(tx, existing.ID, meta); err != nil {
				return err
			}
		} else {
			_ = touchJobVersionTx(tx, existing.ID, meta)
		}
		var refreshed model.Job
		if err := tx.Where("id = ?", existing.ID).First(&refreshed).Error; err != nil {
			return err
		}
		out = &refreshed
		return nil
	})
	return out, err
}

func upsertJobVersionTx(tx *gorm.DB, jobID string, meta RegisterJobMeta) error {
	now := time.Now().UTC()
	var existing model.JobVersion
	err := tx.Where("job_id = ? AND handler_version = ? AND schema_hash = ?", jobID, meta.HandlerVersion, meta.SchemaHash).
		First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		v := model.JobVersion{
			ID:              idgen.New(),
			JobID:           jobID,
			HandlerVersion:  meta.HandlerVersion,
			HandlerMajor:    meta.HandlerMajor,
			SchemaHash:      meta.SchemaHash,
			ParamsSchema:    meta.ParamsSchema,
			IdempotencyMode: model.IdempotencyModeUnknown,
			FirstSeenAt:     now,
			LastSeenAt:      now,
		}
		return tx.Create(&v).Error
	}
	if err != nil {
		return err
	}
	return tx.Model(&model.JobVersion{}).Where("id = ?", existing.ID).Update("last_seen_at", now).Error
}

func touchJobVersionTx(tx *gorm.DB, jobID string, meta RegisterJobMeta) error {
	now := time.Now().UTC()
	return tx.Model(&model.JobVersion{}).
		Where("job_id = ? AND handler_version = ? AND schema_hash = ?", jobID, meta.HandlerVersion, meta.SchemaHash).
		Update("last_seen_at", now).Error
}

func (s *Store) ListJobIDsByInstance(ctx context.Context, instanceID string) ([]string, error) {
	var ids []string
	err := s.db.WithContext(ctx).Model(&model.InstanceJob{}).
		Where("instance_id = ?", instanceID).
		Pluck("job_id", &ids).Error
	if ids == nil {
		ids = []string{}
	}
	return ids, err
}

func (s *Store) ListOnlineDeclaredCrons(ctx context.Context, jobID string) ([]string, error) {
	var crons []string
	err := s.db.WithContext(ctx).Raw(`
		SELECT ij.declared_cron
		FROM instance_jobs ij
		INNER JOIN instances i ON i.id = ij.instance_id
		WHERE ij.job_id = ?
		  AND i.status = ?
		  AND ij.declared_cron IS NOT NULL
		  AND ij.declared_cron != ''
	`, jobID, model.InstanceStatusOnline).Scan(&crons).Error
	if crons == nil {
		crons = []string{}
	}
	return crons, err
}

// ListOnlineDeclaredTimezones 返回在线且声明了 cron 的实例时区。未上传时区的行是空字符串。
func (s *Store) ListOnlineDeclaredTimezones(ctx context.Context, jobID string) ([]string, error) {
	var zones []string
	err := s.db.WithContext(ctx).Raw(`
		SELECT COALESCE(ij.declared_timezone, '')
		FROM instance_jobs ij
		INNER JOIN instances i ON i.id = ij.instance_id
		WHERE ij.job_id = ?
		  AND i.status = ?
		  AND ij.declared_cron IS NOT NULL
		  AND ij.declared_cron != ''
	`, jobID, model.InstanceStatusOnline).Scan(&zones).Error
	if zones == nil {
		zones = []string{}
	}
	return zones, err
}

func (s *Store) RefreshJobDeclaredCron(ctx context.Context, jobID string) error {
	crons, err := s.ListOnlineDeclaredCrons(ctx, jobID)
	if err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for _, c := range crons {
		if c != "" {
			seen[c] = struct{}{}
		}
	}
	updates := map[string]any{"executor_cron_conflict": false, "executor_declared_cron": nil}
	switch len(seen) {
	case 0:
		// keep nil / false
	case 1:
		for c := range seen {
			updates["executor_declared_cron"] = c
		}
	default:
		updates["executor_cron_conflict"] = true
	}
	return s.db.WithContext(ctx).Model(&model.Job{}).Where("id = ?", jobID).Updates(updates).Error
}

type TraitVote struct {
	DataScope    *string
	Compensation *string
	Cancellable  *bool
	Timeout      *uint
}

func (s *Store) ListOnlineTraitVotes(ctx context.Context, jobID string) ([]TraitVote, error) {
	type row struct {
		DataScope    sql.NullString `gorm:"column:declared_data_scope"`
		Compensation sql.NullString `gorm:"column:declared_compensation"`
		Cancellable  sql.NullInt64  `gorm:"column:declared_cancellable"`
		Timeout      sql.NullInt64  `gorm:"column:declared_timeout_seconds"`
	}
	var rows []row
	err := s.db.WithContext(ctx).Raw(`
		SELECT ij.declared_data_scope, ij.declared_compensation, ij.declared_cancellable, ij.declared_timeout_seconds
		FROM instance_jobs ij
		INNER JOIN instances i ON i.id = ij.instance_id
		WHERE ij.job_id = ? AND i.status = ?
	`, jobID, model.InstanceStatusOnline).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]TraitVote, 0, len(rows))
	for _, r := range rows {
		v := TraitVote{}
		if r.DataScope.Valid && r.DataScope.String != "" {
			s := r.DataScope.String
			v.DataScope = &s
		}
		if r.Compensation.Valid && r.Compensation.String != "" {
			s := r.Compensation.String
			v.Compensation = &s
		}
		if r.Cancellable.Valid {
			b := r.Cancellable.Int64 != 0
			v.Cancellable = &b
		}
		if r.Timeout.Valid && r.Timeout.Int64 >= 0 {
			n := uint(r.Timeout.Int64)
			v.Timeout = &n
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Store) UpdateJobColumns(ctx context.Context, jobID string, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.Job{}).Where("id = ?", jobID).Updates(updates).Error
}

func (s *Store) UpdateSchedulesByJob(ctx context.Context, jobID string, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.Schedule{}).Where("job_id = ?", jobID).Updates(updates).Error
}

func (s *Store) CountOnlineInstancesForJob(ctx context.Context, jobID string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Raw(`
		SELECT COUNT(*)
		FROM instance_jobs ij
		INNER JOIN instances i ON i.id = ij.instance_id
		WHERE ij.job_id = ? AND i.status = ?
	`, jobID, model.InstanceStatusOnline).Scan(&n).Error
	return n, err
}
