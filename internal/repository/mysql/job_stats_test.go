package mysql

import (
	"strings"
	"testing"
	"time"

	"github.com/GlassJob/job-center/internal/pkg/clientacl"
)

func TestJobStatsWhereLocksServiceAndSchedule(t *testing.T) {
	enabled := true
	dir := ""
	where, args := jobStatsWhere(JobStatsFilter{
		ServiceID: "svc-1",
		Keyword:   "同步",
		Status:    "ACTIVE",
		Enabled:   &enabled,
		Directory: &dir,
		Schedule:  "on",
	}, clientacl.Filter{})
	for _, piece := range []string{
		"j.service_id = ?",
		"j.status = ?",
		"j.enabled = ?",
		"j.directory_id IS NULL",
		"schedules sc",
		"sc.enabled = 1",
	} {
		if !strings.Contains(where, piece) {
			t.Fatalf("where 缺少 %q：%s", piece, where)
		}
	}
	if !strings.Contains(where, "EXISTS") {
		t.Fatalf("schedule=on 应是 EXISTS：%s", where)
	}
	if len(args) != 1+6+1+1 {
		t.Fatalf("参数个数 = %d，args=%v", len(args), args)
	}
}

func TestJobStatsWhereScheduleOff(t *testing.T) {
	where, args := jobStatsWhere(JobStatsFilter{Schedule: "off"}, clientacl.Filter{})
	if !strings.Contains(where, "NOT EXISTS") {
		t.Fatalf("schedule=off 应是 NOT EXISTS：%s", where)
	}
	if len(args) != 0 {
		t.Fatalf("off 不应追加参数，got %v", args)
	}
}

func TestFillExecutionDayRangeHalfOpenMidnight(t *testing.T) {
	loc := shanghaiLocation()
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, loc).UTC()
	to := time.Date(2026, 12, 3, 0, 0, 0, 0, loc).UTC()
	days := fillExecutionDayRange(from, to, map[string]executionDayRow{
		"2026-12-01": {Day: "2026-12-01", Total: 2, Success: 2},
	})
	if len(days) != 2 {
		t.Fatalf("半开区间应得到 12-01 与 12-02，got %#v", days)
	}
	if days[0].Date != "2026-12-01" || days[0].Total != 2 || days[1].Date != "2026-12-02" || days[1].Total != 0 {
		t.Fatalf("补齐结果不符：%#v", days)
	}
}
