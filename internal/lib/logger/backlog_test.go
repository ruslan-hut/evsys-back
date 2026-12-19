package logger

import (
	"bytes"
	"context"
	"errors"
	"evsys-back/entity"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type memSink struct {
	mu   sync.Mutex
	msgs []*entity.LogMessage
	err  error
	gate chan struct{} // when set, each write waits for it
}

func (s *memSink) WriteBackLog(ctx context.Context, msg *entity.LogMessage) error {
	if s.gate != nil {
		select {
		case <-s.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.msgs = append(s.msgs, msg)
	return nil
}

func (s *memSink) all() []*entity.LogMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*entity.LogMessage(nil), s.msgs...)
}

func setup(level slog.Level) (*slog.Logger, *BackLog, *bytes.Buffer) {
	var file bytes.Buffer
	inner := slog.NewJSONHandler(&file, &slog.HandlerOptions{Level: level})
	b := newBackLog(inner)
	return slog.New(newTeeHandler(inner, b)), b, &file
}

func queued(b *BackLog) []*entity.LogMessage {
	var out []*entity.LogMessage
	for {
		select {
		case m := <-b.queue:
			out = append(out, m)
		default:
			return out
		}
	}
}

func TestTeeMessage(t *testing.T) {
	at := time.Date(2026, 12, 19, 14, 3, 5, 0, time.FixedZone("CET", 3600))
	tests := []struct {
		name     string
		log      func(l *slog.Logger)
		level    string
		category string
		text     string
	}{
		{
			name: "error with module and err",
			log: func(l *slog.Logger) {
				l.With(slog.String("mod", "impl.core")).Error("payment failed", slog.String("error", "card declined"), slog.Int("id", 7))
			},
			level: entity.LogLevelError, category: "impl.core",
			text: `payment failed error="card declined" id=7`,
		},
		{
			name:  "warn without module",
			log:   func(l *slog.Logger) { l.Warn("slow", "ms", 1200) },
			level: entity.LogLevelWarn, text: "slow ms=1200",
		},
		{
			name: "groups flattened",
			log: func(l *slog.Logger) {
				l.WithGroup("req").With("id", "a1").Error("bad", slog.Group("user", "name", "x"))
			},
			level: entity.LogLevelError, text: "bad req.id=a1 req.user.name=x",
		},
		{
			name:  "empty value quoted",
			log:   func(l *slog.Logger) { l.Warn("w", "k", "") },
			level: entity.LogLevelWarn, text: `w k=""`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, b, _ := setup(slog.LevelDebug)
			tt.log(l)
			got := queued(b)
			if len(got) != 1 {
				t.Fatalf("queued %d records, want 1", len(got))
			}
			m := got[0]
			if m.Level != tt.level || m.Category != tt.category || m.Text != tt.text {
				t.Fatalf("got %q %q %q, want %q %q %q", m.Level, m.Category, m.Text, tt.level, tt.category, tt.text)
			}
			if m.Timestamp.Location() != time.UTC || m.Time != m.Timestamp.Format(timeLayout) {
				t.Fatalf("time %q / %v", m.Time, m.Timestamp)
			}
		})
	}

	h := newTeeHandler(slog.NewJSONHandler(&bytes.Buffer{}, nil), newBackLog(slog.NewJSONHandler(&bytes.Buffer{}, nil)))
	r := slog.NewRecord(at, slog.LevelError, "x", 0)
	if m := h.message(r); m.Time != "19-12-2026 13:03:05" || !m.Timestamp.Equal(at) {
		t.Fatalf("utc conversion: %q %v", m.Time, m.Timestamp)
	}
}

func TestTeeLevels(t *testing.T) {
	tests := []struct {
		name      string
		fileLevel slog.Level
		logged    slog.Level
		queued    bool
		inFile    bool
	}{
		{"debug never queued", slog.LevelDebug, slog.LevelDebug, false, true},
		{"info not queued", slog.LevelDebug, slog.LevelInfo, false, true},
		{"warn queued", slog.LevelDebug, slog.LevelWarn, true, true},
		{"error queued", slog.LevelInfo, slog.LevelError, true, true},
		{"file level still applies", slog.LevelError, slog.LevelWarn, true, false},
		{"debug dropped by file level", slog.LevelInfo, slog.LevelDebug, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, b, file := setup(tt.fileLevel)
			l.Log(context.Background(), tt.logged, "msg")
			if got := len(queued(b)) == 1; got != tt.queued {
				t.Fatalf("queued = %v, want %v", got, tt.queued)
			}
			if got := strings.Contains(file.String(), `"msg":"msg"`); got != tt.inFile {
				t.Fatalf("in file = %v, want %v: %s", got, tt.inFile, file.String())
			}
		})
	}
}

// A store that does not answer must not hold up the caller: the queue fills,
// further records are dropped and counted, and logging returns at once.
func TestBackLogNeverBlocks(t *testing.T) {
	l, b, _ := setup(slog.LevelInfo)
	sink := &memSink{gate: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	b.Start(ctx, sink)

	start := time.Now()
	for i := range backLogQueueSize * 3 {
		l.Error("e", "i", i)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("logging took %v with a stuck store", d)
	}
	if b.dropped.Load() == 0 {
		t.Fatal("nothing dropped with a full queue")
	}

	close(sink.gate)
	for deadline := time.Now().Add(5 * time.Second); len(b.queue) > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("queue not written")
		}
	}
	l.Error("after")
	cancel()
	b.Wait()

	msgs := sink.all()
	var note bool
	for _, m := range msgs {
		if m.Category == "logger.backlog" && strings.Contains(m.Text, "records dropped") {
			note = true
		}
	}
	if !note {
		t.Fatal("no back_log note about the dropped records")
	}
	if last := msgs[len(msgs)-1]; last.Text != "after" {
		t.Fatalf("queued records not drained on stop, last %q", last.Text)
	}
}

// A failing store is reported to the file only, never back into the queue.
func TestBackLogWriteErrorNotRequeued(t *testing.T) {
	l, b, file := setup(slog.LevelInfo)
	sink := &memSink{err: errors.New("mongo down")}
	ctx, cancel := context.WithCancel(context.Background())
	l.Error("one")
	b.Start(ctx, sink)
	cancel()
	b.Wait()

	if n := len(b.queue); n != 0 {
		t.Fatalf("%d records queued after a failed write", n)
	}
	if !strings.Contains(file.String(), "mongo down") {
		t.Fatalf("write error not in the file: %s", file.String())
	}
}
