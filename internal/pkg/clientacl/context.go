package clientacl

import (
	"context"

	"github.com/GlassJob/job-center/internal/model"
)

type ctxKey int

const ctxAllowedJobs ctxKey = 1

// WithAllowedJobs 将绑定写入 context。
func WithAllowedJobs(ctx context.Context, bindings []model.ClientAllowedJob) context.Context {
	return context.WithValue(ctx, ctxAllowedJobs, bindings)
}

// AllowedJobsFrom 读取绑定；nil = 不限制。
func AllowedJobsFrom(ctx context.Context) []model.ClientAllowedJob {
	v, _ := ctx.Value(ctxAllowedJobs).([]model.ClientAllowedJob)
	return v
}

// FilterFrom 从 context 构造列表过滤。
func FilterFrom(ctx context.Context) Filter {
	return ListFilter(AllowedJobsFrom(ctx))
}
