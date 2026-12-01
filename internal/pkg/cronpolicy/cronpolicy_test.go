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
	if d := Decide(false, true, "", "", nil); d.Action != ActionNone {
		t.Fatalf("none: %+v", d)
	}
	if d := Decide(false, true, "", "0 * * * * *", []string{"0 * * * * *"}); d.Action != ActionInit || d.Overwritten {
		t.Fatalf("init: %+v", d)
	}
	if d := Decide(false, true, "0 * * * * *", "0 * * * * *", []string{"0 * * * * *"}); d.Action != ActionKeep {
		t.Fatalf("keep: %+v", d)
	}
	d := Decide(false, true, "0 * * * * *", "0 0 * * * *", []string{"0 0 * * * *"})
	if d.Action != ActionConflict || d.WarningCode != CodeConflict || d.Overwritten {
		t.Fatalf("mismatch off: %+v", d)
	}
	d = Decide(true, true, "0 * * * * *", "0 0 * * * *", []string{"0 0 * * * *"})
	if d.Action != ActionOverwrite || !d.Overwritten {
		t.Fatalf("overwrite: %+v", d)
	}
	d = Decide(true, true, "0 * * * * *", "0 0 * * * *", []string{"0 0 * * * *", "0 5 * * * *"})
	if d.Action != ActionConflict || d.WarningCode != CodeInstanceConflict || d.Overwritten {
		t.Fatalf("instance conflict even with priority: %+v", d)
	}
}

func TestShouldDisable(t *testing.T) {
	t.Parallel()
	if ShouldDisable(false, 1, nil) {
		t.Fatal("switch off")
	}
	if ShouldDisable(true, 0, nil) {
		t.Fatal("all offline")
	}
	if !ShouldDisable(true, 1, nil) {
		t.Fatal("one online, no declaration")
	}
	if !ShouldDisable(true, 2, []string{"", ""}) {
		t.Fatal("all omitted")
	}
	if ShouldDisable(true, 2, []string{"0 * * * * *"}) {
		t.Fatal("one still declares")
	}
}

func TestDecideReenable(t *testing.T) {
	t.Parallel()
	d := Decide(true, false, "0 * * * * *", "0 * * * * *", []string{"0 * * * * *"})
	if d.Action != ActionOverwrite || !d.Overwritten {
		t.Fatalf("re-enable: %+v", d)
	}
	d = Decide(false, false, "0 * * * * *", "0 * * * * *", []string{"0 * * * * *"})
	if d.Action != ActionKeep || d.Overwritten {
		t.Fatalf("switch off keeps disabled: %+v", d)
	}
}
