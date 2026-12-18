package otelx

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// errorRepeatInterval — окно, в котором одинаковая ошибка OTel пишется в лог
// один раз. Пока коллектор недоступен, SDK сообщает об ошибке на каждой
// отправке (трейсы — раз в 5s), и без ограничения лог заполнился бы одной
// строкой.
const errorRepeatInterval = time.Minute

// errorLogger — обработчик ошибок OTel. Первая ошибка с данным текстом сразу
// пишется в slog и открывает окно errorRepeatInterval. Повторы в окне только
// считаются; по закрытии окна, если повторы были, пишется итоговая строка
// с их числом (suppressed), и запись удаляется. Поэтому память не растёт от
// ошибок с меняющимся текстом, а счётчик не теряется, когда ошибка прекратилась.
type errorLogger struct {
	ctx context.Context
	log *slog.Logger

	mu   sync.Mutex
	seen map[string]*errorWindow
}

type errorWindow struct {
	err        error // последний повтор — его текст совпадает с первым
	suppressed int
	timer      *time.Timer
}

func newErrorLogger(ctx context.Context, log *slog.Logger) *errorLogger {
	return &errorLogger{ctx: ctx, log: log, seen: map[string]*errorWindow{}}
}

// Handle реализует otel.ErrorHandler.
func (l *errorLogger) Handle(err error) {
	msg := err.Error()
	l.mu.Lock()
	if w, ok := l.seen[msg]; ok {
		w.err = err
		w.suppressed++
		l.mu.Unlock()
		return
	}
	l.seen[msg] = &errorWindow{
		err:   err,
		timer: time.AfterFunc(errorRepeatInterval, func() { l.closeWindow(msg) }),
	}
	l.mu.Unlock()
	l.write(err, 0)
}

// closeWindow закрывает окно ошибки msg и пишет итог, если были повторы.
func (l *errorLogger) closeWindow(msg string) {
	l.mu.Lock()
	w, ok := l.seen[msg]
	delete(l.seen, msg)
	l.mu.Unlock()
	if ok && w.suppressed > 0 {
		l.write(w.err, w.suppressed)
	}
}

// flush закрывает все окна сразу: при Shutdown накопленные счётчики
// не должны пропасть.
func (l *errorLogger) flush() {
	l.mu.Lock()
	windows := l.seen
	l.seen = map[string]*errorWindow{}
	l.mu.Unlock()
	for _, w := range windows {
		w.timer.Stop()
		if w.suppressed > 0 {
			l.write(w.err, w.suppressed)
		}
	}
}

func (l *errorLogger) write(err error, suppressed int) {
	attrs := []slog.Attr{slog.Any("err", err)}
	if suppressed > 0 {
		attrs = append(attrs, slog.Int("suppressed", suppressed))
	}
	l.log.LogAttrs(l.ctx, slog.LevelWarn, "otelx: telemetry error", attrs...)
}
