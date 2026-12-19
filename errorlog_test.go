package otelx

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Ошибка прекратилась: число её повторов всё равно попадает в лог по
// окончании окна, а запись удаляется из памяти.
func TestErrorLoggerSummaryWhenErrorStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var buf syncBuffer
		l := newErrorLogger(t.Context(), slog.New(slog.NewJSONHandler(&buf, nil)))
		for range 3 {
			l.Handle(errors.New("export failed"))
			<-time.After(5 * time.Second)
		}
		<-time.After(errorRepeatInterval)
		synctest.Wait()

		lines := buf.lines()
		if len(lines) != 2 {
			t.Fatalf("got %d lines, want 2 (first, summary):\n%s", len(lines), strings.Join(lines, "\n"))
		}
		if !strings.Contains(lines[1], `"suppressed":2`) || !strings.Contains(lines[1], "export failed") {
			t.Errorf("summary = %s", lines[1])
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		if len(l.seen) != 0 {
			t.Errorf("seen must be empty after the window, got %d", len(l.seen))
		}
	})
}

// Ошибка без повторов: одна строка, без итоговой, запись удалена.
func TestErrorLoggerSingleErrorNoSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var buf syncBuffer
		l := newErrorLogger(t.Context(), slog.New(slog.NewJSONHandler(&buf, nil)))
		l.Handle(errors.New("once"))
		<-time.After(2 * errorRepeatInterval)
		synctest.Wait()
		if n := len(buf.lines()); n != 1 {
			t.Errorf("got %d lines, want 1", n)
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		if len(l.seen) != 0 {
			t.Errorf("seen must be empty, got %d", len(l.seen))
		}
	})
}

// Shutdown пишет накопленные счётчики, не дожидаясь конца окна.
func TestShutdownFlushesSuppressed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var buf syncBuffer
		tel := setup(t, Config{TracesExporter: "none", MetricsExporter: "none"},
			WithLogger(slog.New(slog.NewJSONHandler(&buf, nil))))
		tel.errs.Handle(errors.New("export failed"))
		tel.errs.Handle(errors.New("export failed"))
		if err := tel.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		lines := buf.lines()
		if len(lines) != 2 || !strings.Contains(lines[1], `"suppressed":1`) {
			t.Errorf("want first + summary on shutdown:\n%s", strings.Join(lines, "\n"))
		}
	})
}

// Колбэк таймера закрытого окна, сработавший одновременно с flush, не
// закрывает новое окно той же ошибки и не пишет итог второй раз.
func TestErrorLoggerStaleTimerAfterFlush(t *testing.T) {
	var buf syncBuffer
	l := newErrorLogger(t.Context(), slog.New(slog.NewJSONHandler(&buf, nil)))
	l.Handle(errors.New("export failed"))
	l.Handle(errors.New("export failed"))
	l.mu.Lock()
	stale := l.seen["export failed"]
	l.mu.Unlock()
	l.flush() // первая строка + итог suppressed=1

	l.Handle(errors.New("export failed")) // новое окно
	l.Handle(errors.New("export failed"))
	l.closeWindow("export failed", stale) // запоздавший колбэк старого таймера

	l.mu.Lock()
	current, ok := l.seen["export failed"]
	l.mu.Unlock()
	if !ok || current == stale || current.suppressed != 1 {
		t.Fatalf("new window closed by a stale timer: ok=%v suppressed=%v", ok, current)
	}
	if n := len(buf.lines()); n != 3 {
		t.Errorf("got %d lines, want 3 (first, summary on flush, first of new window):\n%s", n, strings.Join(buf.lines(), "\n"))
	}
	l.flush()
}
