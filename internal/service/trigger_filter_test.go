package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/GlassJob/job-center/internal/model"
)

func TestValidExecutionLinkFilter(t *testing.T) {
	allowed := []string{
		"",
		model.TriggerNoExecution,
		model.ExecStatusPending,
		model.ExecStatusQueued,
		model.ExecStatusDispatching,
		model.ExecStatusRunning,
		model.ExecStatusRetryWait,
		model.ExecStatusSucceeded,
		model.ExecStatusFailed,
		model.ExecStatusCancelled,
		model.ExecStatusTimedOut,
		model.ExecStatusSkipped,
		model.ExecStatusUnknown,
	}
	for _, st := range allowed {
		if !validExecutionLinkFilter(st) {
			t.Fatalf("应接受 %q", st)
		}
	}
	rejected := []string{"BOGUS", model.TriggerFired, model.TriggerClaimed, "none", "failed"}
	for _, st := range rejected {
		if validExecutionLinkFilter(st) {
			t.Fatalf("应拒绝 %q", st)
		}
	}
}

func TestTriggerAPIsRejectUnknownExecutionStatus(t *testing.T) {
	s := &Schedules{}
	ctx := context.Background()
	if _, _, err := s.ListTriggers(ctx, "", "", "", "", "BOGUS", "", "", "", 1, 20); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("列表应拒绝未知执行状态，got %v", err)
	}
	from := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	to := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.TriggerStats(ctx, from, to, "", "", "", "", "FAILED_TYPO", ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("统计应拒绝未知执行状态，got %v", err)
	}
	if !validTriggerStatus(model.TriggerFired) || validExecutionLinkFilter(model.TriggerFired) {
		t.Fatal("FIRED 只属于触点状态，不能当作执行状态")
	}
	if !validExecutionLinkFilter(model.TriggerNoExecution) || !validExecutionLinkFilter(model.ExecStatusFailed) {
		t.Fatal("NONE 与 FAILED 都应是合法筛选，且语义不同")
	}
}
