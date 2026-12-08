package log

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDailyWriterRetention(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	keep := now.AddDate(0, 0, -2).Format(dateLayout)
	drop := now.AddDate(0, 0, -10).Format(dateLayout)
	if err := os.WriteFile(filepath.Join(dir, keep+fileSuffix), []byte("keep\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, drop+fileSuffix), []byte("drop\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	w, err := newDailyWriter(dir, 7)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if _, err := os.Stat(filepath.Join(dir, keep+fileSuffix)); err != nil {
		t.Fatalf("expected kept file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, drop+fileSuffix)); !os.IsNotExist(err) {
		t.Fatalf("expected dropped file removed, err=%v", err)
	}
	today := filepath.Join(dir, now.Format(dateLayout)+fileSuffix)
	if _, err := os.Stat(today); err != nil {
		t.Fatalf("expected today file: %v", err)
	}
}

func TestErrorLogSeparateDir(t *testing.T) {
	dir := t.TempDir()
	logger, closer, err := New(Options{Level: "info", Format: "text", Dir: dir, MaxAgeDays: 7})
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()

	logger.Info("hello info")
	logger.Error("boom", "code", 1)
	_ = closer.Close()

	day := time.Now().Format(dateLayout)
	allBytes, err := os.ReadFile(filepath.Join(dir, subdirApp, day+fileSuffix))
	if err != nil {
		t.Fatal(err)
	}
	errBytes, err := os.ReadFile(filepath.Join(dir, subdirError, day+fileSuffix))
	if err != nil {
		t.Fatal(err)
	}
	allText := string(allBytes)
	errText := string(errBytes)
	if !strings.Contains(allText, "hello info") || !strings.Contains(allText, "boom") {
		t.Fatalf("app log missing entries: %s", allText)
	}
	if strings.Contains(errText, "hello info") {
		t.Fatalf("error log should not contain info: %s", errText)
	}
	if !strings.Contains(errText, "boom") {
		t.Fatalf("error log missing boom: %s", errText)
	}
}
