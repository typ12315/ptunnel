// Package audit 负责连接审计的采集与批量落库。
package audit

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"ptunnel/internal/audit/mac"
	"ptunnel/internal/store"
)

// closeFlushTimeout 关闭时等待写协程排空缓冲并落盘的硬上限，超时后放弃，避免关机卡死。
const closeFlushTimeout = 4 * time.Second

var (
	// errWriterClosed 表示写入器已关闭，后续写入被拒绝。
	errWriterClosed = errors.New("audit: writer closed")
	// errQueueFull 表示队列已满，记录被丢弃（非阻塞，绝不拖慢转发路径）。
	errQueueFull = errors.New("audit: queue full")
)

// auditSink 抽象落库所需的最小存储能力，便于测试注入内存实现；生产环境传入 *store.Store。
type auditSink interface {
	InsertConnLogs(list []*store.ConnLog) error
	FinishConnLogs(list []*store.ConnEnd) error
	UpdateConnLogMAC(connID, mac, source string) error
	DeleteConnLogsBefore(t time.Time, batch int) (int64, error)
}

// Config 审计写入配置。
type Config struct {
	Mode          string // full / sample / off
	SampleRate    int
	QueueSize     int
	RetentionDays int
	MACLookup     bool
}

type itemKind int

const (
	itemStart itemKind = iota
	itemEnd
	itemMAC
)

type item struct {
	kind  itemKind
	log   *store.ConnLog
	end   *store.ConnEnd
	conn  string
	mac   string
	macBy string
}

// Writer 异步批量写入连接审计，队列满时丢弃并计数，绝不阻塞转发路径。
type Writer struct {
	st        auditSink
	cfg       Config
	log       *slog.Logger
	ch        chan item
	dropped   atomic.Int64
	seq       atomic.Int64
	once      sync.Once
	startOnce sync.Once
	started   atomic.Bool
	stop      chan struct{}
	done      chan struct{} // 写协程退出（缓冲已落盘）后关闭
}

// NewWriter 创建审计写入器。
func NewWriter(st *store.Store, cfg Config, logger *slog.Logger) *Writer {
	return newWriterWithSink(st, cfg, logger)
}

// newWriterWithSink 供测试注入内存落库实现，避免拉起真实数据库。
func newWriterWithSink(st auditSink, cfg Config, logger *slog.Logger) *Writer {
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 10000
	}
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = 1
	}
	if cfg.Mode == "" {
		cfg.Mode = "full"
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Writer{
		st:   st,
		cfg:  cfg,
		log:  logger,
		ch:   make(chan item, cfg.QueueSize),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
}

// Start 启动写协程（重复调用只生效一次）。
func (w *Writer) Start() {
	w.startOnce.Do(func() {
		w.started.Store(true)
		go w.loop()
	})
}

// Close 停止写协程并落盘剩余数据。
//
// 先关闭 stop 通知写协程退出；写协程退出前会把队列内剩余事件全部刷盘，
// 随后关闭 done。Close 最多等待 closeFlushTimeout，超时即放弃，保证关机不被卡死。
// 通过 sync.Once 保证并发或重复调用安全：第二次调用会等待第一次完成后直接返回。
func (w *Writer) Close() {
	w.once.Do(func() {
		close(w.stop)
		if !w.started.Load() {
			// 未调用 Start 时临时拉起写协程，复用同一套排空+刷盘逻辑。
			w.startOnce.Do(func() {
				w.started.Store(true)
				go w.loop()
			})
		}
		timer := time.NewTimer(closeFlushTimeout)
		defer timer.Stop()
		select {
		case <-w.done:
		case <-timer.C:
			w.log.Warn("审计写入器关闭超时，部分缓冲可能未落盘")
		}
	})
}

// Dropped 返回因队列满被丢弃的记录数。
func (w *Writer) Dropped() int64 { return w.dropped.Load() }

// QueueLen 返回当前积压数量。
func (w *Writer) QueueLen() int { return len(w.ch) }

// Enabled 是否记录明细。
func (w *Writer) Enabled() bool { return w.cfg.Mode != "off" }

// StartConn 记录连接建立；包含被拒绝的连接。
// 返回 true 表示开始记录已成功入队，调用方才应写结束记录，避免产生悬挂的活跃记录。
func (w *Writer) StartConn(l *store.ConnLog) bool {
	if !w.Enabled() {
		return false
	}
	if w.cfg.Mode == "sample" {
		if w.seq.Add(1)%int64(w.cfg.SampleRate) != 0 {
			return false
		}
	}
	if err := w.push(item{kind: itemStart, log: l}); err != nil {
		return false
	}
	if w.cfg.MACLookup && l.SrcIP != "" {
		// 命中缓存时直接补写，避免每条连接都启动一个 goroutine
		if hw, source, ok := mac.LookupCached(l.SrcIP); ok {
			if hw != "" {
				_ = w.push(item{kind: itemMAC, conn: l.ConnID, mac: hw, macBy: source})
			}
		} else {
			go w.resolveMAC(l.ConnID, l.SrcIP)
		}
	}
	return true
}

// EndConn 记录连接结束。
func (w *Writer) EndConn(e *store.ConnEnd) {
	if !w.Enabled() {
		return
	}
	_ = w.push(item{kind: itemEnd, end: e})
}

func (w *Writer) resolveMAC(connID, ip string) {
	hw, source := mac.Lookup(ip)
	if hw == "" {
		return
	}
	_ = w.push(item{kind: itemMAC, conn: connID, mac: hw, macBy: source})
}

// push 入队；关闭后返回 errWriterClosed，队列满时返回 errQueueFull，绝不阻塞。
// 关闭时不关闭 ch，因此不可能出现向已关闭 channel 发送导致的 panic。
func (w *Writer) push(it item) error {
	select {
	case <-w.stop:
		w.dropped.Add(1)
		return errWriterClosed
	default:
	}
	select {
	case w.ch <- it:
		return nil
	default:
		w.dropped.Add(1)
		return errQueueFull
	}
}

func (w *Writer) loop() {
	defer close(w.done)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var starts []*store.ConnLog
	var ends []*store.ConnEnd
	var macs []item

	flush := func() {
		if len(starts) > 0 {
			if err := w.st.InsertConnLogs(starts); err != nil {
				w.log.Error("写入连接审计失败", "err", err, "count", len(starts))
			}
			starts = starts[:0]
		}
		if len(ends) > 0 {
			if err := w.st.FinishConnLogs(ends); err != nil {
				w.log.Error("回填连接审计失败", "err", err, "count", len(ends))
			}
			ends = ends[:0]
		}
		for _, m := range macs {
			if err := w.st.UpdateConnLogMAC(m.conn, m.mac, m.macBy); err != nil {
				w.log.Warn("补写 MAC 失败", "err", err)
			}
		}
		macs = macs[:0]
	}

	pending := func() int { return len(starts) + len(ends) + len(macs) }

	for {
		select {
		case <-w.stop:
			for {
				select {
				case it := <-w.ch:
					collect(it, &starts, &ends, &macs)
				default:
					flush()
					return
				}
			}
		case it := <-w.ch:
			collect(it, &starts, &ends, &macs)
			if pending() >= 200 {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func collect(it item, starts *[]*store.ConnLog, ends *[]*store.ConnEnd, macs *[]item) {
	switch it.kind {
	case itemStart:
		*starts = append(*starts, it.log)
	case itemEnd:
		*ends = append(*ends, it.end)
	case itemMAC:
		*macs = append(*macs, it)
	}
}

// RunRetention 每日 03:00 清理过期明细，直到 ctx 取消。
func (w *Writer) RunRetention(ctx context.Context) {
	if w.cfg.RetentionDays <= 0 {
		return
	}
	// 每小时检查一次，仅当跨过 03:00 且今天尚未清理时执行，避免同一天重复清理。
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	var lastRun string
	purge := func() {
		lastRun = time.Now().Format("2006-01-02")
		cutoff := time.Now().AddDate(0, 0, -w.cfg.RetentionDays)
		for i := 0; i < 100; i++ {
			n, err := w.st.DeleteConnLogsBefore(cutoff, 5000)
			if err != nil {
				w.log.Warn("清理连接审计失败", "err", err)
				break
			}
			if n == 0 {
				break
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			if now.Hour() != 3 || lastRun == now.Format("2006-01-02") {
				continue
			}
			purge()
		}
	}
}
