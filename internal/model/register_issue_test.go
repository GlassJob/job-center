package model

import "testing"

func TestRegisterIssuesValueScan(t *testing.T) {
	t.Parallel()
	var empty RegisterIssues
	v, err := empty.Value()
	if err != nil || v != nil {
		t.Fatalf("empty value = %#v, %v", v, err)
	}

	in := RegisterIssues{{Kind: "rejected", JobCode: "demo.hello", Code: "INVALID_VERSION", Message: "bad"}}
	raw, err := in.Value()
	if err != nil {
		t.Fatal(err)
	}
	var out RegisterIssues
	if err := out.Scan(raw); err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Code != "INVALID_VERSION" || out[0].JobCode != "demo.hello" {
		t.Fatalf("scan = %#v", out)
	}
	if err := out.Scan(nil); err != nil || out != nil {
		t.Fatalf("nil scan = %#v, %v", out, err)
	}
}
