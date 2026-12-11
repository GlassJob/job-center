package service

// KnownClientScopes 普通客户端可写入的 scope 白名单（不含 *）。
var KnownClientScopes = map[string]struct{}{
	"job.service.view":       {},
	"job.service.manage":     {},
	"job.job.view":           {},
	"job.job.manage":         {},
	"job.execution.trigger":  {},
	"job.execution.cancel":   {},
	"job.schedule.view":      {},
	"job.schedule.manage":    {},
	"job.state.view":         {},
	"job.state.manage":       {},
	"job.credential.view":    {},
	"job.credential.manage":  {},
	"job.instance.view":      {},
	"job.client.view":        {},
	"job.client.manage":      {},
	"job.audit.view":         {},
}
