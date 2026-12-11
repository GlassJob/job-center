package clientacl

import (
	"strings"
	"testing"

	"github.com/GlassJob/job-center/internal/model"
)

func ptrCodes(codes ...string) *[]string {
	c := make([]string, len(codes))
	copy(c, codes)
	return &c
}

func TestJobAndServiceWrite(t *testing.T) {
	all := []model.ClientAllowedJob{
		{ServiceID: "s1", JobCodes: nil},
		{ServiceID: "s2", JobCodes: ptrCodes("demo.*")},
		{ServiceID: "s3", JobCodes: ptrCodes()},
	}
	if !ServiceAllowed(all, "s1") || !ServiceWriteAllowed(all, "s1") {
		t.Fatal("s1 full service")
	}
	if !JobAllowed(all, "s2", "demo.sync") || ServiceWriteAllowed(all, "s2") {
		t.Fatal("s2 limited jobs")
	}
	if JobAllowed(all, "s2", "other") {
		t.Fatal("s2 other denied")
	}
	if !ServiceAllowed(all, "s3") || JobAllowed(all, "s3", "any") || ServiceWriteAllowed(all, "s3") {
		t.Fatal("s3 zero jobs")
	}
	if ServiceAllowed(all, "s9") {
		t.Fatal("unknown service")
	}
	if !Unrestricted(nil) || Unrestricted(all) {
		t.Fatal("unrestricted")
	}
	if !JobAllowed(nil, "x", "y") || !ServiceWriteAllowed(nil, "x") {
		t.Fatal("nil bindings open")
	}
}

func TestListFilterAndJobScopeSQL(t *testing.T) {
	if f := ListFilter(nil); f.Restricted {
		t.Fatal("nil should be unrestricted")
	}

	bindings := []model.ClientAllowedJob{
		{ServiceID: "s1", JobCodes: nil},
		{ServiceID: "s2", JobCodes: ptrCodes("demo.*", "exact.job")},
		{ServiceID: "s3", JobCodes: ptrCodes()},
		{ServiceID: "s4", JobCodes: ptrCodes("*")},
	}
	f := ListFilter(bindings)
	if !f.Restricted || len(f.ServiceIDs) != 4 {
		t.Fatalf("filter meta: %+v", f)
	}

	sql, args := JobScopeSQL("service_id", "job_code", f)
	if sql == "" || sql == "1 = 0" {
		t.Fatalf("expected OR scope, got %q args=%v", sql, args)
	}
	// s3 零任务不贡献分支；s1 整服务、s4 *、s2 精确+前缀应在 SQL 中
	wantSubs := []string{
		"(service_id = ?)", // s1 or s4 style
		"job_code IN ?",
		"job_code LIKE ?",
	}
	for _, sub := range wantSubs {
		if !strings.Contains(sql, sub) {
			t.Fatalf("sql missing %q: %s", sub, sql)
		}
	}

	empty := ListFilter([]model.ClientAllowedJob{
		{ServiceID: "only", JobCodes: ptrCodes()},
	})
	sql, _ = JobScopeSQL("service_id", "job_code", empty)
	if sql != "1 = 0" {
		t.Fatalf("zero-job binding should deny all rows, got %q", sql)
	}
}
