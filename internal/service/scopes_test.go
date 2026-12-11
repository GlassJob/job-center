package service

import (
	"errors"
	"testing"
)

func TestNormalizeScopes(t *testing.T) {
	out, err := normalizeScopes([]string{" job.job.view ", "job.execution.trigger", "job.job.view"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0] != "job.job.view" || out[1] != "job.execution.trigger" {
		t.Fatalf("dedupe/trim: %v", out)
	}

	if _, err := normalizeScopes([]string{"*"}, false); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("reject star for normal clients: %v", err)
	}
	star, err := normalizeScopes([]string{"*"}, true)
	if err != nil || len(star) != 1 || star[0] != "*" {
		t.Fatalf("allow star: %v %v", star, err)
	}

	if _, err := normalizeScopes([]string{"job.unknown"}, false); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("reject unknown scope: %v", err)
	}
}

func TestKnownClientScopesCoverExecutionSplit(t *testing.T) {
	for _, s := range []string{"job.execution.trigger", "job.execution.cancel", "job.job.manage", "job.job.view"} {
		if _, ok := KnownClientScopes[s]; !ok {
			t.Fatalf("missing scope %s", s)
		}
	}
	if _, ok := KnownClientScopes["*"]; ok {
		t.Fatal("* must not be in ordinary whitelist")
	}
}
