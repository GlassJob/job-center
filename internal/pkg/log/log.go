package log

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	fileSuffix  = ".log"
	dateLayout  = "2006-01-02"
	subdirApp   = "app"
	subdirError = "error"
)

type nopCloser struct{}

func (nopCloser) Close() error { return nil }

type multiCloser []io.Closer

func (m multiCloser) Close() error {
	var first error
	for _, c := range m {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Options 日志初始化参数。
type Options struct {
	Level      string
	Format     string
	Dir        string // 空则仅 stdout
	MaxAgeDays int    // 按天文件留存天数；<=0 表示不自动删除
}

// New 创建 slog.Logger。
// dir 非空时按天写入两个子目录：
//   - {dir}/app/YYYY-MM-DD.log（全量）
//   - {dir}/error/YYYY-MM-DD.log（仅 ERROR+）
// dir 为空则仅 stdout。
func New(opts Options) (*slog.Logger, io.Closer, error) {
	minLevel := parseLevel(opts.Level)
	handlerOpts := &slog.HandlerOptions{Level: minLevel}
	text := strings.ToLower(opts.Format) == "text"

	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		return slog.New(newHandler(os.Stdout, text, handlerOpts)), nopCloser{}, nil
	}

	appDir := filepath.Join(dir, subdirApp)
	errDir := filepath.Join(dir, subdirError)
	for _, d := range []string{appDir, errDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return nil, nil, fmt.Errorf("create log dir %q: %w", d, err)
		}
	}

	allW, err := newDailyWriter(appDir, opts.MaxAgeDays)
	if err != nil {
		return nil, nil, err
	}
	errW, err := newDailyWriter(errDir, opts.MaxAgeDays)
	if err != nil {
		_ = allW.Close()
		return nil, nil, err
	}

	allH := newHandler(allW, text, handlerOpts)
	errH := newHandler(errW, text, &slog.HandlerOptions{Level: slog.LevelError})
	return slog.New(multiHandler{allH, errH}), multiCloser{allW, errW}, nil
}

func parseLevel(level string) slog.Level {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func newHandler(w io.Writer, text bool, opts *slog.HandlerOptions) slog.Handler {
	if text {
		return slog.NewTextHandler(w, opts)
	}
	return slog.NewJSONHandler(w, opts)
}

type multiHandler []slog.Handler

func (m multiHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, h := range m {
		if h.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (m multiHandler) Handle(ctx context.Context, r slog.Record) error {
	var first error
	for _, h := range m {
		if !h.Enabled(ctx, r.Level) {
			continue
		}
		if err := h.Handle(ctx, r.Clone()); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (m multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	out := make(multiHandler, len(m))
	for i, h := range m {
		out[i] = h.WithAttrs(attrs)
	}
	return out
}

func (m multiHandler) WithGroup(name string) slog.Handler {
	out := make(multiHandler, len(m))
	for i, h := range m {
		out[i] = h.WithGroup(name)
	}
	return out
}

type dailyWriter struct {
	dir        string
	maxAgeDays int

	mu   sync.Mutex
	day  string
	file *os.File
}

func newDailyWriter(dir string, maxAgeDays int) (*dailyWriter, error) {
	w := &dailyWriter{dir: dir, maxAgeDays: maxAgeDays}
	if err := w.rotateLocked(time.Now()); err != nil {
		return nil, err
	}
	w.cleanupLocked(time.Now())
	return w, nil
}

func (w *dailyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	day := now.Format(dateLayout)
	if w.file == nil || day != w.day {
		if err := w.rotateLocked(now); err != nil {
			return 0, err
		}
		w.cleanupLocked(now)
	}
	return w.file.Write(p)
}

func (w *dailyWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *dailyWriter) rotateLocked(now time.Time) error {
	day := now.Format(dateLayout)
	path := filepath.Join(w.dir, day+fileSuffix)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return fmt.Errorf("open log file %q: %w", path, err)
	}
	if w.file != nil {
		_ = w.file.Close()
	}
	w.file = f
	w.day = day
	return nil
}

func (w *dailyWriter) cleanupLocked(now time.Time) {
	if w.maxAgeDays <= 0 {
		return
	}
	cutoff := now.AddDate(0, 0, -w.maxAgeDays).Format(dateLayout)
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, fileSuffix) {
			continue
		}
		day := strings.TrimSuffix(name, fileSuffix)
		if _, err := time.Parse(dateLayout, day); err != nil {
			continue
		}
		if day < cutoff {
			_ = os.Remove(filepath.Join(w.dir, name))
		}
	}
}
