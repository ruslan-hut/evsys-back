package logger

import (
	"context"
	"evsys-back/entity"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	backLogLevel     = slog.LevelWarn
	backLogQueueSize = 1024
	backLogTimeout   = 5 * time.Second
	moduleKey        = "mod"
	timeLayout       = "02-01-2006 15:04:05"
)

// BackLogSink stores a backend log record; the MongoDB store writes back_log.
type BackLogSink interface {
	WriteBackLog(ctx context.Context, msg *entity.LogMessage) error
}

// BackLog copies the records of Warn and above to a sink, the back_log the
// /log/backend page reads. Records are queued and written by one goroutine,
// so a slow or unreachable store never holds up the caller: a full queue
// drops the record. Records logged before Start wait in the queue.
type BackLog struct {
	queue   chan *entity.LogMessage
	dropped atomic.Int64
	// log reaches the file handler only: what the writer reports must not
	// come back through the tee into its own queue.
	log  *slog.Logger
	done chan struct{}
	once sync.Once
}

func newBackLog(file slog.Handler) *BackLog {
	return &BackLog{
		queue: make(chan *entity.LogMessage, backLogQueueSize),
		log:   slog.New(file).With(slog.String(moduleKey, "logger.backlog")),
		done:  make(chan struct{}),
	}
}

// Start runs the writer until ctx is cancelled; then the queued records are
// written within a short deadline and Wait returns. Only the first call counts.
func (b *BackLog) Start(ctx context.Context, sink BackLogSink) {
	b.once.Do(func() { go b.run(ctx, sink) })
}

// Wait blocks until the writer started by Start has stopped.
func (b *BackLog) Wait() {
	<-b.done
}

func (b *BackLog) enqueue(msg *entity.LogMessage) {
	select {
	case b.queue <- msg:
	default:
		b.dropped.Add(1)
	}
}

func (b *BackLog) run(ctx context.Context, sink BackLogSink) {
	defer close(b.done)
	for {
		select {
		case msg := <-b.queue:
			b.write(context.Background(), sink, msg)
		case <-ctx.Done():
			b.drain(sink)
			return
		}
	}
}

func (b *BackLog) drain(sink BackLogSink) {
	ctx, cancel := context.WithTimeout(context.Background(), backLogTimeout)
	defer cancel()
	for ctx.Err() == nil {
		select {
		case msg := <-b.queue:
			b.write(ctx, sink, msg)
		default:
			return
		}
	}
}

func (b *BackLog) write(ctx context.Context, sink BackLogSink, msg *entity.LogMessage) {
	ctx, cancel := context.WithTimeout(ctx, backLogTimeout)
	defer cancel()
	if err := sink.WriteBackLog(ctx, msg); err != nil {
		b.log.Error("write back_log", slog.String("error", err.Error()))
		return
	}
	if n := b.dropped.Swap(0); n > 0 {
		b.log.Warn("back_log queue full, records dropped", slog.Int64("count", n))
		now := time.Now().UTC()
		note := &entity.LogMessage{
			Time:      now.Format(timeLayout),
			Level:     entity.LogLevelWarn,
			Category:  "logger.backlog",
			Text:      fmt.Sprintf("back_log queue full: %d records dropped", n),
			Timestamp: now,
		}
		if err := sink.WriteBackLog(ctx, note); err != nil {
			b.log.Error("write back_log", slog.String("error", err.Error()))
		}
	}
}

// teeHandler passes every record to the file handler and copies those of
// backLogLevel and above to the BackLog.
type teeHandler struct {
	inner  slog.Handler
	out    *BackLog
	attrs  []slog.Attr // With attributes, keys already prefixed by their groups
	prefix string      // open groups, "a.b."
}

func newTeeHandler(inner slog.Handler, out *BackLog) *teeHandler {
	return &teeHandler{inner: inner, out: out}
}

func (h *teeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= backLogLevel || h.inner.Enabled(ctx, level)
}

func (h *teeHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= backLogLevel {
		h.out.enqueue(h.message(r))
	}
	if h.inner.Enabled(ctx, r.Level) {
		return h.inner.Handle(ctx, r)
	}
	return nil
}

func (h *teeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.inner = h.inner.WithAttrs(attrs)
	c.attrs = make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	c.attrs = append(c.attrs, h.attrs...)
	for _, a := range attrs {
		c.attrs = appendFlat(c.attrs, h.prefix, a)
	}
	return &c
}

func (h *teeHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.inner = h.inner.WithGroup(name)
	c.prefix = h.prefix + name + "."
	return &c
}

// message turns a record into a back_log entry: the "mod" attribute becomes
// the category, the other attributes follow the message as key=value.
func (h *teeHandler) message(r slog.Record) *entity.LogMessage {
	attrs := make([]slog.Attr, 0, len(h.attrs)+r.NumAttrs())
	attrs = append(attrs, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		attrs = appendFlat(attrs, h.prefix, a)
		return true
	})

	var category string
	var text strings.Builder
	text.WriteString(r.Message)
	for _, a := range attrs {
		if a.Key == moduleKey {
			category = a.Value.String()
			continue
		}
		text.WriteByte(' ')
		text.WriteString(a.Key)
		text.WriteByte('=')
		text.WriteString(quote(a.Value.String()))
	}

	t := r.Time
	if t.IsZero() {
		t = time.Now()
	}
	t = t.UTC()
	return &entity.LogMessage{
		Time:      t.Format(timeLayout),
		Level:     levelMark(r.Level),
		Category:  category,
		Text:      text.String(),
		Timestamp: t,
	}
}

// appendFlat resolves a and appends it, groups flattened into dotted keys;
// empty attributes and empty groups are left out, as slog handlers do.
func appendFlat(dst []slog.Attr, prefix string, a slog.Attr) []slog.Attr {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return dst
	}
	if a.Value.Kind() == slog.KindGroup {
		p := prefix
		if a.Key != "" {
			p = prefix + a.Key + "."
		}
		for _, g := range a.Value.Group() {
			dst = appendFlat(dst, p, g)
		}
		return dst
	}
	a.Key = prefix + a.Key
	return append(dst, a)
}

func quote(s string) string {
	if s == "" || strings.ContainsAny(s, " =\"\t\n") {
		return strconv.Quote(s)
	}
	return s
}

func levelMark(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return entity.LogLevelError
	case l >= slog.LevelWarn:
		return entity.LogLevelWarn
	default:
		return entity.LogLevelInfo
	}
}
