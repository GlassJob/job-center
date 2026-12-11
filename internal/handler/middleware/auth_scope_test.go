package middleware

import "testing"

func TestHasAnyScope(t *testing.T) {
	cases := []struct {
		name   string
		have   []string
		want   []string
		allow  bool
	}{
		{"star", []string{"*"}, []string{"job.job.manage"}, true},
		{"exact", []string{"job.execution.trigger"}, []string{"job.execution.trigger", "job.job.manage"}, true},
		{"manage_compat_trigger", []string{"job.job.manage"}, []string{"job.execution.trigger", "job.job.manage"}, true},
		{"trigger_not_manage", []string{"job.execution.trigger"}, []string{"job.job.manage"}, false},
		{"view_not_trigger", []string{"job.job.view"}, []string{"job.execution.trigger", "job.job.manage"}, false},
		{"empty_have", nil, []string{"job.job.view"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hasAnyScope(tc.have, tc.want...)
			if got != tc.allow {
				t.Fatalf("have=%v wantAny=%v got=%v allow=%v", tc.have, tc.want, got, tc.allow)
			}
		})
	}
}
