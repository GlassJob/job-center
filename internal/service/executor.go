package service

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/auth"
	"github.com/GlassJob/job-center/internal/pkg/cronpolicy"
	"github.com/GlassJob/job-center/internal/pkg/idgen"
	"github.com/GlassJob/job-center/internal/pkg/jobmeta"
	"github.com/GlassJob/job-center/internal/pkg/jobtraits"
	"github.com/GlassJob/job-center/internal/pkg/netutil"
	"github.com/GlassJob/job-center/internal/repository/mysql"
	"github.com/GlassJob/job-center/pkg/protocol"
)

var (
	ErrUnauthorized = errors.New("unauthorized")
	ErrSessionStale = errors.New("session replaced")
)

const systemAuditClientID = "00000000-0000-0000-0000-000000000000"

type Executor struct {
	store           *mysql.Store
	schedules       *Schedules
	pepper          string
	nodeID          string
	skew            time.Duration
	nonces          *auth.NonceCache
	defaultTimezone string
}

func NewExecutor(store *mysql.Store, pepper, nodeID string, skew time.Duration) *Executor {
	if skew <= 0 {
		skew = 5 * time.Minute
	}
	return &Executor{
		store:           store,
		pepper:          pepper,
		nodeID:          nodeID,
		skew:            skew,
		nonces:          auth.NewNonceCache(10 * time.Minute),
		defaultTimezone: "Asia/Shanghai",
	}
}

func (s *Executor) SetSchedules(schedules *Schedules) {
	s.schedules = schedules
}

func (s *Executor) SetDefaultTimezone(tz string) {
	if tz = strings.TrimSpace(tz); tz != "" {
		s.defaultTimezone = tz
	}
}

// Session 连接内会话（auth 成功后持有）。
type Session struct {
	CredentialID    string
	ServiceID       string
	ServiceCode     string
	InstanceID      string
	InstanceKey     string
	SessionID       string
	SessionEpoch    uint64
	AllowedJobCodes *[]string
	Registered      bool
}

// AuthenticateHMAC WS auth.request：验签 + IP 白名单 + 开启会话骨架。
func (s *Executor) AuthenticateHMAC(ctx context.Context, req protocol.AuthRequest, peerIP string) (*Session, *protocol.AuthResponse, error) {
	method := strings.TrimSpace(strings.ToLower(req.Method))
	if method == "" {
		method = "hmac"
	}
	if method != "hmac" {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrProtocolUnsupported, Message: "unsupported auth method"}}, nil
	}
	code := strings.TrimSpace(req.Code)
	credID := strings.TrimSpace(req.CredentialID)
	instKey := strings.TrimSpace(req.InstanceKey)
	if code == "" || credID == "" || instKey == "" || req.Timestamp == "" || req.Nonce == "" || req.Signature == "" {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "missing auth fields"}}, nil
	}
	ts, err := strconv.ParseInt(req.Timestamp, 10, 64)
	if err != nil {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "bad timestamp"}}, nil
	}
	diff := time.Now().Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > int64(s.skew/time.Second) {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "timestamp skew"}}, nil
	}
	if !s.nonces.Use(credID, req.Nonce) {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "nonce replay"}}, nil
	}

	ver, ok := pickProtocolVersion(req.ProtocolVersions)
	if !ok {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrProtocolUnsupported, Message: "no common protocol version"}}, nil
	}

	row, err := s.store.GetCredentialForAuth(ctx, credID)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "invalid credential"}}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if row.ServiceCode != code ||
		(row.Status != model.CredentialStatusActive && row.Status != model.CredentialStatusRotating) {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "invalid credential"}}, nil
	}
	if row.ExpiresAt != nil && !row.ExpiresAt.After(time.Now().UTC()) {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "invalid credential"}}, nil
	}
	if row.ServiceStatus != model.ServiceStatusActive {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthServiceDisabled, Message: "service is disabled"}}, nil
	}
	if !netutil.IPAllowed(row.AllowedIPs, peerIP) {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthIPDenied, Message: "ip not allowed"}}, nil
	}
	if len(row.SecretEnc) == 0 {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "credential not ready for hmac"}}, nil
	}
	secret, err := auth.DecryptSecret(s.pepper, row.SecretEnc)
	if err != nil {
		return nil, nil, err
	}
	canon := auth.ExecutorAuthCanonical(code, credID, instKey, req.Timestamp, req.Nonce)
	if !auth.VerifySignature(secret, canon, req.Signature) {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "invalid credential"}}, nil
	}
	s.store.TouchCredentialUsed(ctx, row.ID, peerIP)

	lang := strings.TrimSpace(req.SDK.Language)
	if lang == "" {
		lang = "unknown"
	}
	sessionID := idgen.New()
	now := time.Now().UTC()
	inst, err := s.store.UpsertInstanceOnRegister(ctx, mysql.RegisterInstanceInput{
		ServiceID:       row.ServiceID,
		InstanceKey:     instKey,
		SessionID:       sessionID,
		Environment:     "dev",
		Hostname:        instKey,
		IPAddress:       peerIP,
		Language:        lang,
		SDKVersion:      strings.TrimSpace(req.SDK.Version),
		ProtocolVersion: ver,
		StartedAt:       now,
		Status:          model.InstanceStatusRegistering,
		MaxConcurrency:  0,
		GatewayNodeID:   s.nodeID,
	})
	if errors.Is(err, mysql.ErrConflict) {
		return nil, &protocol.AuthResponse{OK: false, Error: &protocol.ErrorBody{Code: protocol.ErrAuthInvalidCredential, Message: "instance_key belongs to another service"}}, nil
	}
	if err != nil {
		return nil, nil, err
	}

	sess := &Session{
		CredentialID:    row.ID,
		ServiceID:       row.ServiceID,
		ServiceCode:     row.ServiceCode,
		InstanceID:      inst.ID,
		InstanceKey:     inst.InstanceKey,
		SessionID:       inst.SessionID,
		SessionEpoch:    inst.SessionEpoch,
		AllowedJobCodes: row.AllowedJobCodes,
	}
	return sess, &protocol.AuthResponse{
		OK:              true,
		SessionID:       sess.SessionID,
		SessionEpoch:    int64(sess.SessionEpoch),
		InstanceID:      sess.InstanceID,
		ProtocolVersion: ver,
		ServerTime:      protocol.FormatTime(time.Now()),
	}, nil
}

func pickProtocolVersion(versions []string) (string, bool) {
	for _, v := range versions {
		if v == protocol.Version || v == "1.1" || v == "1.0" || v == "1" {
			return protocol.Version, true
		}
	}
	return "", false
}

func (s *Executor) RegisterWithSession(ctx context.Context, sess *Session, req protocol.RegisterRequest, peerIP string, createSession bool) (*protocol.RegisterResponse, error) {
	req.ServiceCode = strings.TrimSpace(req.ServiceCode)
	req.InstanceKey = strings.TrimSpace(req.InstanceKey)
	if req.ServiceCode == "" || req.InstanceKey == "" {
		return &protocol.RegisterResponse{OK: false, Error: &protocol.ErrorBody{Code: "INVALID_INPUT", Message: "code and instance_key required"}}, nil
	}
	if sess.ServiceCode != "" && req.ServiceCode != sess.ServiceCode {
		return &protocol.RegisterResponse{OK: false, Error: &protocol.ErrorBody{Code: "REGISTER_SERVICE_MISMATCH", Message: "code differs from authenticated service"}}, nil
	}
	if sess.InstanceKey != "" && req.InstanceKey != sess.InstanceKey {
		return &protocol.RegisterResponse{OK: false, Error: &protocol.ErrorBody{Code: "REGISTER_INSTANCE_MISMATCH", Message: "instance_key differs from authenticated instance"}}, nil
	}
	if len(req.InstanceKey) > 128 {
		return &protocol.RegisterResponse{OK: false, Error: &protocol.ErrorBody{Code: "INVALID_INPUT", Message: "instance_key too long"}}, nil
	}
	if strings.TrimSpace(req.Runtime.Language) == "" {
		return &protocol.RegisterResponse{OK: false, Error: &protocol.ErrorBody{Code: "INVALID_INPUT", Message: "runtime.language required"}}, nil
	}

	ack := &protocol.RegisterResponse{OK: true, InstanceStatus: model.InstanceStatusOnline}
	type prepared struct {
		decl     protocol.JobDecl
		ver      jobmeta.Version
		schema   map[string]any
		hash     string
		maxConc  *uint
		handler  string
		cron     *string
		timezone *string
		traits   jobtraits.Parsed
	}
	seen := map[string]bool{}
	var jobs []prepared
	var allowed []string
	if sess.AllowedJobCodes != nil {
		allowed = *sess.AllowedJobCodes
	}

	for _, j := range req.Jobs {
		code := strings.TrimSpace(j.Code)
		reject := func(codeName, msg string) {
			ack.RejectedJobs = append(ack.RejectedJobs, protocol.JobIssue{JobCode: code, Code: codeName, Message: msg})
		}
		if code == "" {
			reject("INVALID_JOB_CODE", "job_code required")
			continue
		}
		if seen[code] {
			reject("DUPLICATE_JOB", "job_code declared more than once")
			continue
		}
		seen[code] = true
		if !jobmeta.JobCodeRe.MatchString(code) {
			reject("INVALID_JOB_CODE", "invalid job_code")
			continue
		}
		if !jobmeta.JobAllowed(allowed, code) {
			reject("JOB_NOT_ALLOWED", "credential is not allowed to register this job_code")
			continue
		}
		rawVer := strings.TrimSpace(j.HandlerVersion)
		ver, err := jobmeta.ParseVersion(rawVer)
		if err != nil {
			reject("INVALID_VERSION", "处理版本 "+strconv.Quote(rawVer)+" 无效，须写成 1.2.3 这种形式，不能带前缀 v")
			continue
		}
		canon, hash, err := jobmeta.NormalizeSchema(j.ParamsSchema)
		if err != nil {
			reject("INVALID_SCHEMA", err.Error())
			continue
		}
		var schemaObj map[string]any
		if string(canon) != jobmeta.EmptySchemaJSON {
			_ = json.Unmarshal(canon, &schemaObj)
		}
		name := strings.TrimSpace(j.Name)
		if name == "" {
			name = code
		}
		j.Name = name
		var maxPtr *uint
		if j.MaxConcurrency > 0 {
			v := uint(j.MaxConcurrency)
			maxPtr = &v
		}
		parsed := jobtraits.Parse(j.Traits, j.TimeoutSeconds)
		for _, w := range parsed.Warnings {
			codeName := jobtraits.CodeInvalidTraits
			if strings.Contains(w, "timeout") {
				codeName = jobtraits.CodeInvalidTimeout
			}
			ack.Warnings = append(ack.Warnings, protocol.JobIssue{JobCode: code, Code: codeName, Message: w})
		}
		handler := strings.TrimSpace(j.Handler)
		if handler == "" {
			handler = code
		}
		var cron *string
		if j.DefaultCron != nil {
			c := strings.TrimSpace(*j.DefaultCron)
			if c == "" {
				cron = nil
			} else if err := jobmeta.ValidateCron(c); err != nil {
				ack.Warnings = append(ack.Warnings, protocol.JobIssue{JobCode: code, Code: "INVALID_DEFAULT_CRON", Message: err.Error()})
			} else {
				cron = &c
			}
		}
		var declaredTZ *string
		if j.DefaultTimezone != nil {
			z := strings.TrimSpace(*j.DefaultTimezone)
			if z != "" {
				if err := jobmeta.ValidTimezone(z); err != nil {
					ack.Warnings = append(ack.Warnings, protocol.JobIssue{JobCode: code, Code: "INVALID_DEFAULT_TIMEZONE", Message: err.Error()})
				} else {
					declaredTZ = &z
				}
			}
		}
		jobs = append(jobs, prepared{
			decl: j, ver: ver, schema: schemaObj, hash: hash, maxConc: maxPtr, handler: handler, cron: cron, timezone: declaredTZ, traits: parsed,
		})
	}
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].decl.Code < jobs[k].decl.Code })

	env := strings.TrimSpace(req.Environment)
	if env == "" {
		env = "dev"
	}
	// 0 = 不限制实例并发；正整数为上限。
	maxConc := uint(0)
	if req.Capacity.MaxConcurrency > 0 {
		maxConc = uint(req.Capacity.MaxConcurrency)
	}
	hostname := req.InstanceKey
	var reportedIP string
	var pid *uint
	if req.Host != nil {
		if strings.TrimSpace(req.Host.Hostname) != "" {
			hostname = req.Host.Hostname
		}
		reportedIP = strings.TrimSpace(req.Host.IP)
		if req.Host.PID > 0 {
			v := uint(req.Host.PID)
			pid = &v
		}
	}
	startedAt := time.Now().UTC()
	if t := parseRFC3339(req.StartedAt); t != nil {
		startedAt = *t
	}

	var inst *model.Instance
	var err error
	if createSession || sess.InstanceID == "" {
		sessionID := idgen.New()
		inst, err = s.store.UpsertInstanceOnRegister(ctx, mysql.RegisterInstanceInput{
			ServiceID:       sess.ServiceID,
			InstanceKey:     req.InstanceKey,
			SessionID:       sessionID,
			Environment:     env,
			Hostname:        hostname,
			IPAddress:       peerIP,
			ReportedIP:      reportedIP,
			PID:             pid,
			Language:        strings.TrimSpace(req.Runtime.Language),
			RuntimeVersion:  strings.TrimSpace(req.Runtime.Version),
			SDKVersion:      strings.TrimSpace(req.SDKVersion),
			ProtocolVersion: protocol.Version,
			AppVersion:      strings.TrimSpace(req.Deployment.Version),
			GitCommit:       strings.TrimSpace(req.Deployment.GitCommit),
			BuildTime:       parseRFC3339(req.Deployment.BuildTime),
			StartedAt:       startedAt,
			Status:          model.InstanceStatusOnline,
			MaxConcurrency:  maxConc,
			GatewayNodeID:   s.nodeID,
		})
	} else {
		// 已 auth：同 epoch 更新元数据，不升 epoch
		inst, err = s.store.UpdateInstanceRegistration(ctx, sess.InstanceID, sess.SessionEpoch, mysql.RegisterInstanceInput{
			Environment:     env,
			Hostname:        hostname,
			IPAddress:       peerIP,
			ReportedIP:      reportedIP,
			PID:             pid,
			Language:        strings.TrimSpace(req.Runtime.Language),
			RuntimeVersion:  strings.TrimSpace(req.Runtime.Version),
			SDKVersion:      strings.TrimSpace(req.SDKVersion),
			ProtocolVersion: protocol.Version,
			AppVersion:      strings.TrimSpace(req.Deployment.Version),
			GitCommit:       strings.TrimSpace(req.Deployment.GitCommit),
			BuildTime:       parseRFC3339(req.Deployment.BuildTime),
			StartedAt:       startedAt,
			Status:          model.InstanceStatusOnline,
			MaxConcurrency:  maxConc,
			GatewayNodeID:   s.nodeID,
		})
	}
	if errors.Is(err, mysql.ErrConflict) {
		return &protocol.RegisterResponse{OK: false, Error: &protocol.ErrorBody{Code: "INSTANCE_SERVICE_MISMATCH", Message: "instance_key belongs to another service"}}, nil
	}
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, ErrSessionStale
	}
	if err != nil {
		return nil, err
	}

	accepted := make([]protocol.AcceptedJob, 0, len(jobs))
	ijobs := make([]model.InstanceJob, 0, len(jobs))
	for _, j := range jobs {
		upgrade := true
		wasNew := false
		existing, gerr := s.store.GetJobByCode(ctx, sess.ServiceID, j.decl.Code)
		if errors.Is(gerr, mysql.ErrNotFound) {
			wasNew = true
		} else if gerr == nil && existing.HandlerVersion != "" {
			cur, perr := jobmeta.ParseVersion(existing.HandlerVersion)
			if perr == nil && j.ver.Compare(cur) < 0 {
				upgrade = false
			}
		} else if gerr != nil {
			return nil, gerr
		}
		meta := mysql.RegisterJobMeta{
			Name:           j.decl.Name,
			Description:    strings.TrimSpace(j.decl.Description),
			Language:       strings.TrimSpace(req.Runtime.Language),
			Handler:        j.handler,
			HandlerVersion: j.ver.Raw,
			HandlerMajor:   uint(j.ver.Major),
			ParamsSchema:   j.schema,
			SchemaHash:     j.hash,
		}
		job, err := s.store.ApplyJobRegistration(ctx, sess.ServiceID, j.decl.Code, meta, upgrade)
		if err != nil {
			return nil, err
		}
		accepted = append(accepted, protocol.AcceptedJob{JobCode: j.decl.Code, JobID: job.ID})
		ijobs = append(ijobs, model.InstanceJob{
			ID:                   idgen.New(),
			InstanceID:           inst.ID,
			JobID:                job.ID,
			HandlerVersion:       j.ver.Raw,
			HandlerMajor:         uint(j.ver.Major),
			SchemaHash:           j.hash,
			MaxConcurrency:       j.maxConc,
			DeclaredCron:         j.cron,
			DeclaredTimezone:     j.timezone,
			DeclaredDataScope:    j.traits.DataScope,
			DeclaredCompensation: j.traits.Compensation,
			DeclaredCancellable:  j.traits.Cancellable,
			DeclaredTimeout:      timeoutVote(j.traits),
			RegisteredAt:         time.Now().UTC(),
		})
		_ = wasNew
	}
	if err := s.store.ReplaceInstanceJobs(ctx, inst.ID, ijobs); err != nil {
		return nil, err
	}
	for i, j := range jobs {
		if err := s.store.RefreshJobDeclaredCron(ctx, accepted[i].JobID); err != nil {
			return nil, err
		}
		var declared string
		if j.cron != nil {
			declared = *j.cron
			accepted[i].DeclaredCron = &declared
		}
		traitWarns, terr := s.applyJobTraits(ctx, j.decl.Code, accepted[i].JobID)
		if terr != nil {
			return nil, terr
		}
		ack.Warnings = append(ack.Warnings, traitWarns...)
		res, err := s.applyDefaultCron(ctx, j.decl.Code, accepted[i].JobID, declared, j.timezone)
		if err != nil {
			return nil, err
		}
		if declared != "" || res.Overwritten || res.Disabled {
			accepted[i].EffectiveCron = ptrNonEmpty(res.Effective)
			if res.Overwritten || declared != "" {
				accepted[i].Overwritten = ptrBool(res.Overwritten)
			}
		}
		if res.Disabled {
			accepted[i].Disabled = ptrBool(true)
		}
		if res.Overwritten {
			accepted[i].Disabled = ptrBool(false)
		}
		if res.Warn != nil {
			ack.Warnings = append(ack.Warnings, *res.Warn)
		}
	}

	sess.InstanceID = inst.ID
	sess.SessionID = inst.SessionID
	sess.SessionEpoch = inst.SessionEpoch
	sess.Registered = true

	ack.InstanceID = inst.ID
	ack.InstanceKey = inst.InstanceKey
	ack.SessionID = inst.SessionID
	ack.SessionEpoch = int64(inst.SessionEpoch)
	ack.InstanceStatus = inst.Status
	ack.AcceptedJobs = accepted
	if err := s.store.SetRegisterIssues(ctx, inst.ID, registerIssues(ack)); err != nil {
		return nil, err
	}
	// 注册会把 running_count 写成 0；按仍在 DISPATCHING/ACKNOWLEDGED/RUNNING 的 attempt 立即校正，
	// 避免刚上线就被超卖派发，执行器回 CAPACITY_FULL。
	if n, err := s.store.CountActiveAttemptsForInstance(ctx, inst.ID); err == nil {
		_ = s.store.SetInstanceRunningCount(ctx, inst.ID, uint(n))
	}
	s.wakeClaim()
	return ack, nil
}

func registerIssues(ack *protocol.RegisterResponse) model.RegisterIssues {
	if ack == nil {
		return nil
	}
	issues := make(model.RegisterIssues, 0, len(ack.RejectedJobs)+len(ack.Warnings))
	for _, item := range ack.RejectedJobs {
		issues = append(issues, model.RegisterIssue{
			Kind: "rejected", JobCode: item.JobCode, Code: item.Code, Message: item.Message,
		})
	}
	for _, item := range ack.Warnings {
		issues = append(issues, model.RegisterIssue{
			Kind: "warning", JobCode: item.JobCode, Code: item.Code, Message: item.Message,
		})
	}
	return issues
}

type defaultCronResult struct {
	Effective   string
	Overwritten bool
	Disabled    bool
	Warn        *protocol.JobIssue
}

func (s *Executor) applyDefaultCron(ctx context.Context, jobCode, jobID, declared string, declaredTZ *string) (defaultCronResult, error) {
	job, err := s.store.GetJobByID(ctx, jobID)
	if err != nil {
		return defaultCronResult{}, err
	}
	online, err := s.store.ListOnlineDeclaredCrons(ctx, jobID)
	if err != nil {
		return defaultCronResult{}, err
	}
	onlineCount, err := s.store.CountOnlineInstancesForJob(ctx, jobID)
	if err != nil {
		return defaultCronResult{}, err
	}
	existing, err := s.store.GetScheduleByJobAndCode(ctx, jobID, "default")
	if err != nil && !errors.Is(err, mysql.ErrNotFound) {
		return defaultCronResult{}, err
	}
	var current string
	enabled := false
	if existing != nil {
		current = existing.CronExpression
		enabled = existing.Enabled
	}
	if existing != nil && existing.Enabled &&
		cronpolicy.ShouldDisable(job.ExecutorCronPriority, int(onlineCount), online) {
		updated, derr := s.disableDefaultSchedule(ctx, jobID, existing, "all online instances omitted default_cron")
		if derr != nil {
			return defaultCronResult{Effective: current}, derr
		}
		_ = updated
		return defaultCronResult{
			Disabled: true,
			Warn: &protocol.JobIssue{
				JobCode: jobCode,
				Code:    cronpolicy.CodeDisabled,
				Message: "default schedule disabled because all online instances omitted default_cron",
			},
		}, nil
	}
	tz, tzConflict, tzErr := s.agreedTimezone(ctx, jobID)
	if tzErr != nil {
		return defaultCronResult{}, tzErr
	}
	ownTZ := s.defaultTimezone
	if declaredTZ != nil && strings.TrimSpace(*declaredTZ) != "" {
		ownTZ = strings.TrimSpace(*declaredTZ)
	}
	var tzWarn *protocol.JobIssue
	if tzConflict {
		tz = ""
		tzWarn = &protocol.JobIssue{
			JobCode: jobCode,
			Code:    "DEFAULT_TIMEZONE_INSTANCE_CONFLICT",
			Message: "online instances declared different default_timezone; timezone not overwritten",
		}
	}
	d := cronpolicy.Decide(job.ExecutorCronPriority, enabled, current, declared, online)
	var result defaultCronResult
	switch d.Action {
	case cronpolicy.ActionInit:
		if existing != nil {
			updated, oerr := s.overwriteDefaultCron(ctx, jobID, existing, current, declared, tz)
			if oerr != nil {
				return defaultCronResult{Effective: current}, oerr
			}
			_ = updated
			result = defaultCronResult{Effective: declared, Overwritten: true}
		} else {
			sch, ierr := s.insertDefaultSchedule(ctx, jobID, declared, firstNonEmpty(tz, ownTZ))
			if ierr != nil {
				return defaultCronResult{}, ierr
			}
			s.refreshTriggers(ctx, sch)
			result = defaultCronResult{Effective: declared}
		}
	case cronpolicy.ActionOverwrite:
		if existing == nil {
			sch, ierr := s.insertDefaultSchedule(ctx, jobID, declared, firstNonEmpty(tz, ownTZ))
			if ierr != nil {
				return defaultCronResult{}, ierr
			}
			s.refreshTriggers(ctx, sch)
			result = defaultCronResult{Effective: declared, Overwritten: true}
		} else {
			if _, oerr := s.overwriteDefaultCron(ctx, jobID, existing, current, declared, tz); oerr != nil {
				return defaultCronResult{Effective: current}, oerr
			}
			result = defaultCronResult{Effective: declared, Overwritten: true}
		}
	case cronpolicy.ActionConflict:
		result = defaultCronResult{Effective: current, Warn: &protocol.JobIssue{JobCode: jobCode, Code: d.WarningCode, Message: d.Message}}
	default:
		result = defaultCronResult{Effective: current}
	}
	if result.Warn == nil {
		result.Warn = tzWarn
	} else if tzWarn != nil {
		result.Warn.Message = result.Warn.Message + "; " + tzWarn.Message
	}
	if job.ExecutorCronPriority && tz != "" && existing != nil && !result.Overwritten && !result.Disabled && existing.Timezone != tz {
		updated, uerr := s.store.UpdateScheduleTimezone(ctx, jobID, existing.ID, tz, "executor-register")
		if uerr != nil {
			return result, uerr
		}
		s.refreshTriggers(ctx, updated)
	}
	return result, nil
}

func (s *Executor) agreedTimezone(ctx context.Context, jobID string) (string, bool, error) {
	raw, err := s.store.ListOnlineDeclaredTimezones(ctx, jobID)
	if err != nil {
		return "", false, err
	}
	if len(raw) == 0 {
		return "", false, nil
	}
	resolved := make([]string, 0, len(raw))
	for _, zone := range raw {
		zone = strings.TrimSpace(zone)
		if zone == "" {
			zone = s.defaultTimezone
		}
		resolved = append(resolved, zone)
	}
	value, conflict := cronpolicy.Consensus(resolved)
	return value, conflict, nil
}

func (s *Executor) overwriteDefaultCron(ctx context.Context, jobID string, existing *model.Schedule, before, declared, timezone string) (*model.Schedule, error) {
	updated, err := s.store.OverwriteScheduleCron(ctx, jobID, existing.ID, declared, timezone, "executor-register")
	if err != nil {
		return nil, err
	}
	s.refreshTriggers(ctx, updated)
	after := map[string]any{"cron_expression": declared, "enabled": true, "job_id": jobID}
	if timezone != "" {
		after["timezone"] = timezone
	}
	_ = s.store.InsertAudit(ctx, mysql.AuditRow{
		ClientID:     systemAuditClientID,
		OperatorName: "executor-register",
		Action:       "schedule.overwrite_default_cron",
		Permission:   "job.schedule.manage",
		ResourceType: "schedule",
		ResourceID:   existing.ID,
		Before:       map[string]any{"cron_expression": before, "enabled": existing.Enabled, "timezone": existing.Timezone},
		After:        after,
		Result:       "SUCCESS",
	})
	return updated, nil
}

func (s *Executor) disableDefaultSchedule(ctx context.Context, jobID string, existing *model.Schedule, reason string) (*model.Schedule, error) {
	updated, err := s.store.DisableSchedule(ctx, jobID, existing.ID, "executor-register")
	if err != nil {
		return nil, err
	}
	s.refreshTriggers(ctx, updated)
	_ = s.store.InsertAudit(ctx, mysql.AuditRow{
		ClientID:     systemAuditClientID,
		OperatorName: "executor-register",
		Action:       "schedule.disable_default_cron",
		Permission:   "job.schedule.manage",
		ResourceType: "schedule",
		ResourceID:   existing.ID,
		Before:       map[string]any{"enabled": true, "cron_expression": existing.CronExpression},
		After:        map[string]any{"enabled": false, "job_id": jobID, "reason": reason},
		Result:       "SUCCESS",
	})
	return updated, nil
}

func (s *Executor) reconcileDisabledDefault(ctx context.Context, jobID string) {
	job, err := s.store.GetJobByID(ctx, jobID)
	if err != nil {
		return
	}
	online, err := s.store.ListOnlineDeclaredCrons(ctx, jobID)
	if err != nil {
		return
	}
	n, err := s.store.CountOnlineInstancesForJob(ctx, jobID)
	if err != nil {
		return
	}
	existing, err := s.store.GetScheduleByJobAndCode(ctx, jobID, "default")
	if err != nil || existing == nil {
		return
	}
	if !existing.Enabled {
		return
	}
	if cronpolicy.ShouldDisable(job.ExecutorCronPriority, int(n), online) {
		_, _ = s.disableDefaultSchedule(ctx, jobID, existing, "all online instances omitted default_cron")
	}
}

func timeoutVote(p jobtraits.Parsed) *uint {
	if !p.TimeoutOK {
		return nil
	}
	n := p.Timeout
	return &n
}

func (s *Executor) applyJobTraits(ctx context.Context, jobCode, jobID string) ([]protocol.JobIssue, error) {
	votes, err := s.store.ListOnlineTraitVotes(ctx, jobID)
	if err != nil {
		return nil, err
	}
	scopes := make([]*string, 0, len(votes))
	comps := make([]*string, 0, len(votes))
	cancels := make([]*bool, 0, len(votes))
	timeouts := make([]*uint, 0, len(votes))
	for _, v := range votes {
		scopes = append(scopes, v.DataScope)
		comps = append(comps, v.Compensation)
		cancels = append(cancels, v.Cancellable)
		timeouts = append(timeouts, v.Timeout)
	}
	var warns []protocol.JobIssue
	jobUpd := map[string]any{}
	schUpd := map[string]any{}
	if scope, ok, conflict := agreedString(scopes); conflict {
		warns = append(warns, protocol.JobIssue{JobCode: jobCode, Code: jobtraits.CodeTraitsConflict, Message: "online instances declared different data_scope"})
	} else if ok {
		jobUpd["data_scope"] = scope
		if jobtraits.LocksConcurrency(scope) {
			jobUpd["supports_state"] = true
			schUpd["concurrency_policy"] = model.ConcurrencyForbid
			schUpd["concurrency_scope"] = model.ConcurrencyScopeJob
			schUpd["max_concurrency"] = 1
		}
	}
	if comp, ok, conflict := agreedString(comps); conflict {
		warns = append(warns, protocol.JobIssue{JobCode: jobCode, Code: jobtraits.CodeTraitsConflict, Message: "online instances declared different compensation"})
	} else if ok {
		jobUpd["compensation"] = comp
		if misfire, retries, pok := jobtraits.CompensationPolicy(comp); pok {
			schUpd["misfire_policy"] = misfire
			schUpd["max_retries"] = retries
		}
	}
	if cancel, ok, conflict := agreedBool(cancels); conflict {
		warns = append(warns, protocol.JobIssue{JobCode: jobCode, Code: jobtraits.CodeTraitsConflict, Message: "online instances declared different cancellable"})
	} else if ok {
		jobUpd["supports_cancel"] = cancel
	}
	if timeout, ok, conflict := agreedUint(timeouts); conflict {
		warns = append(warns, protocol.JobIssue{JobCode: jobCode, Code: jobtraits.CodeTimeoutConflict, Message: "online instances declared different timeout_seconds"})
	} else if ok {
		jobUpd["default_timeout_seconds"] = timeout
		schUpd["timeout_seconds"] = timeout
	}
	if err := s.store.UpdateJobColumns(ctx, jobID, jobUpd); err != nil {
		return nil, err
	}
	if err := s.store.UpdateSchedulesByJob(ctx, jobID, schUpd); err != nil {
		return nil, err
	}
	return warns, nil
}

func agreedString(vals []*string) (string, bool, bool) {
	seen := map[string]struct{}{}
	for _, v := range vals {
		if v == nil || *v == "" {
			continue
		}
		seen[*v] = struct{}{}
	}
	switch len(seen) {
	case 0:
		return "", false, false
	case 1:
		for s := range seen {
			return s, true, false
		}
	default:
		return "", false, true
	}
	return "", false, false
}

func agreedBool(vals []*bool) (bool, bool, bool) {
	seen := map[bool]struct{}{}
	for _, v := range vals {
		if v == nil {
			continue
		}
		seen[*v] = struct{}{}
	}
	switch len(seen) {
	case 0:
		return false, false, false
	case 1:
		for b := range seen {
			return b, true, false
		}
	default:
		return false, false, true
	}
	return false, false, false
}

func agreedUint(vals []*uint) (uint, bool, bool) {
	seen := map[uint]struct{}{}
	for _, v := range vals {
		if v == nil {
			continue
		}
		seen[*v] = struct{}{}
	}
	switch len(seen) {
	case 0:
		return 0, false, false
	case 1:
		for n := range seen {
			return n, true, false
		}
	default:
		return 0, false, true
	}
	return 0, false, false
}

func (s *Executor) insertDefaultSchedule(ctx context.Context, jobID, cron, timezone string) (*model.Schedule, error) {
	if timezone == "" {
		timezone = s.defaultTimezone
	}
	job, err := s.store.GetJobByID(ctx, jobID)
	if err != nil {
		return nil, err
	}
	scope, comp := "", ""
	if job.DataScope != nil {
		scope = *job.DataScope
	}
	if job.Compensation != nil {
		comp = *job.Compensation
	}
	sch := &model.Schedule{
		ID:             idgen.New(),
		JobID:          jobID,
		Code:           "default",
		Name:           "default",
		Enabled:        true,
		ManualEnabled:  true,
		CronExpression: cron,
		Timezone:       timezone,
		TimeoutSeconds: job.DefaultTimeoutSeconds,
		ConfigSource:   model.ScheduleConfigSourceDefault,
		UpdatedBy:      "executor-register",
	}
	if misfire, retries, ok := jobtraits.CompensationPolicy(comp); ok {
		sch.MisfirePolicy = misfire
		sch.MaxRetries = retries
	}
	if jobtraits.LocksConcurrency(scope) {
		sch.ConcurrencyPolicy = model.ConcurrencyForbid
		sch.ConcurrencyScope = model.ConcurrencyScopeJob
		sch.MaxConcurrency = 1
	}
	if err := s.store.CreateSchedule(ctx, sch); err != nil {
		if errors.Is(err, mysql.ErrConflict) {
			existing, gerr := s.store.GetScheduleByJobAndCode(ctx, jobID, "default")
			if gerr != nil {
				return nil, gerr
			}
			return existing, nil
		}
		return nil, err
	}
	return sch, nil
}

func (s *Executor) wakeClaim() {
	if s.schedules != nil {
		s.schedules.WakeClaim()
	}
}

func (s *Executor) refreshTriggers(ctx context.Context, sch *model.Schedule) {
	if s.schedules == nil || sch == nil {
		return
	}
	s.schedules.RefreshTriggersAfterCronChange(ctx, sch)
}

func (s *Executor) HeartbeatWithSession(ctx context.Context, sess *Session, req protocol.HeartbeatRequest) (*protocol.HeartbeatResponse, error) {
	draining := strings.EqualFold(req.Status, model.InstanceStatusDraining)
	var maxPtr *uint
	if req.MaxConcurrency != nil {
		v := uint(0)
		if *req.MaxConcurrency > 0 {
			v = uint(*req.MaxConcurrency)
		}
		maxPtr = &v
	}
	running := req.Running
	if running < 0 {
		running = 0
	}
	status, err := s.store.HeartbeatInstance(ctx, sess.InstanceID, sess.SessionEpoch, uint(running), maxPtr, draining)
	if errors.Is(err, mysql.ErrNotFound) {
		return nil, NotFoundf("实例未注册")
	}
	if err != nil {
		return nil, err
	}
	return &protocol.HeartbeatResponse{
		ServerTime:     protocol.FormatTime(time.Now()),
		InstanceStatus: status,
	}, nil
}

func (s *Executor) UnregisterWithSession(ctx context.Context, sess *Session) error {
	if err := s.store.SetInstanceDraining(ctx, sess.InstanceID, sess.SessionEpoch); err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return ErrSessionStale
		}
		return err
	}
	return nil
}

func (s *Executor) Disconnect(ctx context.Context, sess *Session) error {
	if sess == nil || sess.InstanceID == "" {
		return nil
	}
	jobIDs, err := s.store.ListJobIDsByInstance(ctx, sess.InstanceID)
	if err != nil {
		return err
	}
	if err := s.store.MarkInstanceDisconnected(ctx, sess.InstanceID, sess.SessionEpoch, model.InstanceStatusOffline); err != nil {
		return err
	}
	for _, jobID := range jobIDs {
		_ = s.store.RefreshJobDeclaredCron(ctx, jobID)
		s.reconcileDisabledDefault(ctx, jobID)
	}
	return nil
}

func parseRFC3339(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339, raw)
	}
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}
