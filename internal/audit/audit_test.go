package audit

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"ptunnel/internal/store"
)

// fakeSink 内存版落库实现，用于验证 Writer 的排空与刷盘行为。
type fakeSink struct {
	mu      sync.Mutex
	starts  []*store.ConnLog
	ends    []*store.ConnEnd
	macs    []string
	deleted int64
}

func (f *fakeSink) InsertConnLogs(list []*store.ConnLog) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, list...)
	return nil
}

func (f *fakeSink) FinishConnLogs(list []*store.ConnEnd) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ends = append(f.ends, list...)
	return nil
}

func (f *fakeSink) UpdateConnLogMAC(connID, mac, source string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.macs = append(f.macs, connID)
	return nil
}

func (f *fakeSink) DeleteConnLogsBefore(t time.Time, batch int) (int64, error) {
	return f.deleted, nil
}

func (f *fakeSink) counts() (int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.starts), len(f.ends), len(f.macs)
}

func newTestWriter(t *testing.T) (*Writer, *fakeSink) {
	t.Helper()
	sink := &fakeSink{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := newWriterWithSink(sink, Config{Mode: "full", QueueSize: 20000}, logger)
	return w, sink
}

// TestWriterCloseFlushesBufferedEvents 验证 Close 返回前，Close 之前写入的事件已全部落库。
func TestWriterCloseFlushesBufferedEvents(t *testing.T) {
	tests := []struct {
		name   string
		starts int
		ends   int
		macs   int
	}{
		{name: "少量事件（仅关闭时刷盘）", starts: 5, ends: 5, macs: 3},
		{name: "超过批阈值（中途多次刷盘）", starts: 250, ends: 120, macs: 40},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, sink := newTestWriter(t)
			w.Start()
			for i := 0; i < tt.starts; i++ {
				id := fmt.Sprintf("c-start-%d", i)
				if err := w.push(item{kind: itemStart, log: &store.ConnLog{ConnID: id}}); err != nil {
					t.Fatalf("写入开始事件失败: %v", err)
				}
			}
			for i := 0; i < tt.ends; i++ {
				id := fmt.Sprintf("c-end-%d", i)
				if err := w.push(item{kind: itemEnd, end: &store.ConnEnd{ConnID: id}}); err != nil {
					t.Fatalf("写入结束事件失败: %v", err)
				}
			}
			for i := 0; i < tt.macs; i++ {
				id := fmt.Sprintf("c-mac-%d", i)
				if err := w.push(item{kind: itemMAC, conn: id, mac: "aa:bb:cc:dd:ee:ff", macBy: "arp"}); err != nil {
					t.Fatalf("写入 MAC 事件失败: %v", err)
				}
			}

			w.Close()

			gotStarts, gotEnds, gotMACs := sink.counts()
			if gotStarts != tt.starts {
				t.Errorf("开始事件落库数量 = %d, 期望 %d", gotStarts, tt.starts)
			}
			if gotEnds != tt.ends {
				t.Errorf("结束事件落库数量 = %d, 期望 %d", gotEnds, tt.ends)
			}
			if gotMACs != tt.macs {
				t.Errorf("MAC 事件落库数量 = %d, 期望 %d", gotMACs, tt.macs)
			}
		})
	}
}

// TestWriterCloseFlushesWithoutStart 验证未调用 Start 时，Close 仍会排空并落库已入队事件。
func TestWriterCloseFlushesWithoutStart(t *testing.T) {
	w, sink := newTestWriter(t)
	const n = 3
	for i := 0; i < n; i++ {
		if err := w.push(item{kind: itemStart, log: &store.ConnLog{ConnID: fmt.Sprintf("c-%d", i)}}); err != nil {
			t.Fatalf("写入开始事件失败: %v", err)
		}
	}
	w.Close()

	if got, _, _ := sink.counts(); got != n {
		t.Errorf("开始事件落库数量 = %d, 期望 %d", got, n)
	}
}

// TestWriterDoubleClose 验证重复/并发 Close 不会 panic。
func TestWriterDoubleClose(t *testing.T) {
	tests := []struct {
		name  string
		close func(*Writer)
	}{
		{
			name: "顺序两次",
			close: func(w *Writer) {
				w.Close()
				w.Close()
			},
		},
		{
			name: "并发两次",
			close: func(w *Writer) {
				var wg sync.WaitGroup
				wg.Add(2)
				for i := 0; i < 2; i++ {
					go func() {
						defer wg.Done()
						w.Close()
					}()
				}
				wg.Wait()
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, _ := newTestWriter(t)
			w.Start()
			tt.close(w)
		})
	}
}

// TestWriterWriteAfterCloseReturnsError 验证关闭后写入返回错误而非 panic。
func TestWriterWriteAfterCloseReturnsError(t *testing.T) {
	w, _ := newTestWriter(t)
	w.Start()
	w.Close()

	tests := []struct {
		name string
		do   func() error
	}{
		{
			name: "push 返回 errWriterClosed",
			do: func() error {
				return w.push(item{kind: itemStart, log: &store.ConnLog{ConnID: "after-close"}})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.do(); !errors.Is(err, errWriterClosed) {
				t.Fatalf("期望 errWriterClosed, 实际 %v", err)
			}
		})
	}

	// 对外方法关闭后应安全返回，不得 panic。
	if w.StartConn(&store.ConnLog{ConnID: "x"}) {
		t.Error("关闭后 StartConn 应返回 false")
	}
	w.EndConn(&store.ConnEnd{ConnID: "x"})
}
