package cronpolicy

import "testing"

func TestConsensus(t *testing.T) {
	t.Parallel()
	if v, c := Consensus(nil); v != "" || c {
		t.Fatalf("empty: %q %v", v, c)
	}
	if v, c := Consensus([]string{"", "0 * * * * *", "0 * * * * *"}); v != "0 * * * * *" || c {
		t.Fatalf("agree: %q %v", v, c)
	}
	if v, c := Consensus([]string{"0 * * * * *", "0 0 * * * *"}); v != "" || !c {
		t.Fatalf("conflict: %q %v", v, c)
	}
}

func TestDecide(t *testing.T) {
	t.Parallel()
	if d := Decide(false, "", "", nil); d.Action != ActionNone {
		t.Fatalf("none: %+v", d)
	}
	if d := Decide(false, "", "0 * * * * *", []string{"0 * * * * *"}); d.Action != ActionInit || d.Overwritten {
		t.Fatalf("init: %+v", d)
	}
	if d := Decide(false, "0 * * * * *", "0 * * * * *", []string{"0 * * * * *"}); d.Action != ActionKeep {
		t.Fatalf("keep: %+v", d)
	}
	d := Decide(false, "0 * * * * *", "0 0 * * * *", []string{"0 0 * * * *"})
	if d.Action != ActionConflict || d.WarningCode != CodeConflict || d.Overwritten {
		t.Fatalf("mismatch off: %+v", d)
	}
	d = Decide(true, "0 * * * * *", "0 0 * * * *", []string{"0 0 * * * *"})
	if d.Action != ActionOverwrite || !d.Overwritten {
		t.Fatalf("overwrite: %+v", d)
	}
	d = Decide(true, "0 * * * * *", "0 0 * * * *", []string{"0 0 * * * *", "0 5 * * * *"})
	if d.Action != ActionConflict || d.WarningCode != CodeInstanceConflict || d.Overwritten {
		t.Fatalf("instance conflict even with priority: %+v", d)
	}
}
