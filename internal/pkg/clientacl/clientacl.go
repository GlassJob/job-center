package clientacl

import (
	"strings"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/jobmeta"
	"gorm.io/gorm"
)

// Unrestricted NULL bindings = no resource restriction.
func Unrestricted(bindings []model.ClientAllowedJob) bool {
	return bindings == nil
}

// ServiceAllowed 服务是否在绑定中（或不受限）。
func ServiceAllowed(bindings []model.ClientAllowedJob, serviceID string) bool {
	if Unrestricted(bindings) {
		return true
	}
	sid := strings.TrimSpace(serviceID)
	if sid == "" {
		return false
	}
	for i := range bindings {
		if bindings[i].ServiceID == sid {
			return true
		}
	}
	return false
}

// entryFor 返回服务条目；未找到返回 nil。
func entryFor(bindings []model.ClientAllowedJob, serviceID string) *model.ClientAllowedJob {
	sid := strings.TrimSpace(serviceID)
	for i := range bindings {
		if bindings[i].ServiceID == sid {
			return &bindings[i]
		}
	}
	return nil
}

// JobAllowed 任务 code 是否允许（依赖服务在绑定中）。
func JobAllowed(bindings []model.ClientAllowedJob, serviceID, jobCode string) bool {
	if Unrestricted(bindings) {
		return true
	}
	e := entryFor(bindings, serviceID)
	if e == nil {
		return false
	}
	if e.JobCodes == nil {
		return true
	}
	return jobmeta.JobAllowed(*e.JobCodes, jobCode)
}

// ServiceWriteAllowed 仅当该服务条目存在且 job_codes == null（整服务）时允许服务级写。
func ServiceWriteAllowed(bindings []model.ClientAllowedJob, serviceID string) bool {
	if Unrestricted(bindings) {
		return true
	}
	e := entryFor(bindings, serviceID)
	if e == nil {
		return false
	}
	return e.JobCodes == nil
}

// ServiceIDs 返回绑定中的服务 ID 列表；不受限时返回 nil。
func ServiceIDs(bindings []model.ClientAllowedJob) []string {
	if Unrestricted(bindings) {
		return nil
	}
	out := make([]string, 0, len(bindings))
	for i := range bindings {
		out = append(out, bindings[i].ServiceID)
	}
	return out
}

// Filter 供列表查询使用。
type Filter struct {
	Restricted bool
	// ServiceIDs 允许的服务；Restricted 且为空 = 无任何服务
	ServiceIDs []string
	// PerServiceCodes：serviceID -> nil=该服务全部任务；非 nil=code 模式列表（可为空=零任务）
	PerServiceCodes map[string]*[]string
}

// ListFilter 从绑定构造列表过滤；Unrestricted 时 Restricted=false。
func ListFilter(bindings []model.ClientAllowedJob) Filter {
	if Unrestricted(bindings) {
		return Filter{Restricted: false}
	}
	f := Filter{
		Restricted:      true,
		ServiceIDs:      make([]string, 0, len(bindings)),
		PerServiceCodes: make(map[string]*[]string, len(bindings)),
	}
	for i := range bindings {
		sid := bindings[i].ServiceID
		f.ServiceIDs = append(f.ServiceIDs, sid)
		f.PerServiceCodes[sid] = bindings[i].JobCodes
	}
	return f
}

// ApplyServiceScope 限制查询落在允许的 service_id 集合（列名含表别名，如 "e.service_id"）。
func ApplyServiceScope(q *gorm.DB, serviceCol string, f Filter) *gorm.DB {
	if !f.Restricted {
		return q
	}
	if len(f.ServiceIDs) == 0 {
		return q.Where("1 = 0")
	}
	return q.Where(serviceCol+" IN ?", f.ServiceIDs)
}

// JobScopeSQL 返回可嵌入 WHERE 的片段与参数；不受限时 sql 为空。
func JobScopeSQL(serviceCol, codeCol string, f Filter) (string, []any) {
	if !f.Restricted {
		return "", nil
	}
	if len(f.ServiceIDs) == 0 {
		return "1 = 0", nil
	}
	parts := make([]string, 0, len(f.ServiceIDs))
	args := make([]any, 0, len(f.ServiceIDs)*4)
	for _, sid := range f.ServiceIDs {
		codes := f.PerServiceCodes[sid]
		if codes == nil {
			parts = append(parts, "("+serviceCol+" = ?)")
			args = append(args, sid)
			continue
		}
		if len(*codes) == 0 {
			continue // 零任务：不贡献 OR 分支
		}
		exact := make([]string, 0)
		likes := make([]string, 0)
		star := false
		for _, c := range *codes {
			c = strings.TrimSpace(c)
			if c == "" {
				continue
			}
			if c == "*" {
				star = true
				break
			}
			if p, ok := strings.CutSuffix(c, "*"); ok {
				likes = append(likes, p+"%")
			} else {
				exact = append(exact, c)
			}
		}
		if star {
			parts = append(parts, "("+serviceCol+" = ?)")
			args = append(args, sid)
			continue
		}
		sub := make([]string, 0, 1+len(likes))
		subArgs := make([]any, 0, 1+len(exact)+len(likes))
		subArgs = append(subArgs, sid)
		if len(exact) > 0 {
			sub = append(sub, codeCol+" IN ?")
			subArgs = append(subArgs, exact)
		}
		for _, like := range likes {
			sub = append(sub, codeCol+" LIKE ?")
			subArgs = append(subArgs, like)
		}
		if len(sub) == 0 {
			continue
		}
		parts = append(parts, "("+serviceCol+" = ? AND ("+strings.Join(sub, " OR ")+"))")
		args = append(args, subArgs...)
	}
	if len(parts) == 0 {
		return "1 = 0", nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// ApplyJobScope 按服务 + job code 模式限制（serviceCol/codeCol 含表别名）。
func ApplyJobScope(q *gorm.DB, serviceCol, codeCol string, f Filter) *gorm.DB {
	sql, args := JobScopeSQL(serviceCol, codeCol, f)
	if sql == "" {
		return q
	}
	return q.Where(sql, args...)
}
