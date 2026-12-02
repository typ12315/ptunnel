package clientmgr

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/yamux"

	"ptunnel/internal/tunnel"
)

// testYamuxPair 建立一对通过 net.Pipe 连接的 yamux 会话，用于本包测试。
func testYamuxPair(t *testing.T) (*yamux.Session, *yamux.Session) {
	t.Helper()
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	cfg.EnableKeepAlive = false

	c1, c2 := net.Pipe()
	srv, err := yamux.Server(c1, cfg)
	if err != nil {
		t.Fatalf("创建服务端 yamux 会话失败: %v", err)
	}
	cli, err := yamux.Client(c2, cfg)
	if err != nil {
		_ = srv.Close()
		t.Fatalf("创建客户端 yamux 会话失败: %v", err)
	}
	t.Cleanup(func() {
		_ = srv.Close()
		_ = cli.Close()
	})
	return srv, cli
}

// waitGoroutinesAtMost 反复轮询，直到协程数不超过 max 或超时。
func waitGoroutinesAtMost(t *testing.T, max int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		n := runtime.NumGoroutine()
		if n <= max {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("协程未释放：当前 %d，期望不超过 %d", n, max)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// lockedBuffer 是并发安全的日志缓冲区，供断言日志内容使用。
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitForLog(t *testing.T, buf *lockedBuffer, substr string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if strings.Contains(buf.String(), substr) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("未在 %s 内看到日志 %q，实际日志: %s", within, substr, buf.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestSessionCloseReasonConcurrent 验证并发 closeWithReason 与控制流读取下线原因
// 之间没有数据竞争（需配合 -race 运行）。
func TestSessionCloseReasonConcurrent(t *testing.T) {
	srv, _ := testYamuxPair(t)
	ctrlConn, ctrlPeer := net.Pipe()
	t.Cleanup(func() { _ = ctrlPeer.Close() })

	s := &Session{
		ClientID: "c1",
		mux:      srv,
		ctrl:     tunnel.NewControl(ctrlConn),
		closed:   make(chan struct{}),
	}

	var writers sync.WaitGroup
	for i := 0; i < 16; i++ {
		writers.Add(1)
		go func(i int) {
			defer writers.Done()
			s.closeWithReason(fmt.Sprintf("原因-%d", i))
		}(i)
	}

	stop := make(chan struct{})
	var readers sync.WaitGroup
	readers.Add(1)
	go func() {
		defer readers.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = s.Reason()
			}
		}
	}()

	writers.Wait()
	close(stop)
	readers.Wait()

	if got := s.Reason(); got == "" {
		t.Fatal("下线原因未被记录")
	}
}

// TestAwaitStreamTimeoutReleasesGoroutine 验证握手超时后会关闭 yamux 会话，
// 使阻塞在 AcceptStream 的协程得以退出，而不是永久泄漏。
func TestAwaitStreamTimeoutReleasesGoroutine(t *testing.T) {
	before := runtime.NumGoroutine()

	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	cfg.EnableKeepAlive = false
	c1, c2 := net.Pipe()
	srv, err := yamux.Server(c1, cfg)
	if err != nil {
		t.Fatalf("创建 yamux 会话失败: %v", err)
	}
	t.Cleanup(func() {
		_ = srv.Close()
		_ = c2.Close()
	})

	m := &Manager{opts: Options{HandshakeTimeout: 80 * time.Millisecond}}
	conn, err := m.awaitStream(srv)
	if err == nil {
		t.Fatal("握手超时应返回错误")
	}
	if conn != nil {
		t.Fatal("握手超时不应返回连接")
	}

	// 超时后会话应已关闭：再次 AcceptStream 必须立即返回错误而不是继续阻塞。
	acceptDone := make(chan error, 1)
	go func() {
		_, e := srv.AcceptStream()
		acceptDone <- e
	}()
	select {
	case e := <-acceptDone:
		if e == nil {
			t.Fatal("超时后会话仍接受到了新流")
		}
	case <-time.After(time.Second):
		t.Fatal("超时后会话未关闭，AcceptStream 仍在阻塞")
	}

	waitGoroutinesAtMost(t, before+1, 2*time.Second)
}

// TestAcceptUserStreamsExitsOnSessionClose 验证会话关闭后，接收控制协程与
// 数据流处理协程都会退出，协程数回到基线。
func TestAcceptUserStreamsExitsOnSessionClose(t *testing.T) {
	before := runtime.NumGoroutine()

	srv, cli := testYamuxPair(t)
	m := &Manager{
		opts: Options{MaxStreams: 4},
		log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	started := make(chan struct{}, 1)
	m.UserStream = func(clientID, remoteAddr string, c net.Conn) {
		started <- struct{}{}
		_, _ = io.Copy(io.Discard, c)
	}

	s := &Session{ClientID: "u1", ClientKind: "user", mux: srv, closed: make(chan struct{})}
	go m.acceptUserStreams(s)

	stream, err := cli.OpenStream()
	if err != nil {
		t.Fatalf("打开数据流失败: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("数据流处理协程未启动")
	}

	// 关闭会话后，处理协程因流被关闭而退出，接收协程因 AcceptStream 报错而退出。
	s.closeWithReason("测试结束")
	_ = stream.Close()
	_ = cli.Close()

	waitGoroutinesAtMost(t, before+1, 2*time.Second)
}

// TestAcceptUserStreamsOverLimitLogged 验证超过单会话并发上限时，新数据流被
// 显式拒绝并记录告警日志，而不是静默丢弃。
func TestAcceptUserStreamsOverLimitLogged(t *testing.T) {
	srv, cli := testYamuxPair(t)
	buf := &lockedBuffer{}
	logger := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	m := &Manager{
		opts: Options{MaxStreams: 1},
		log:  logger,
	}
	started := make(chan struct{}, 1)
	block := make(chan struct{})
	m.UserStream = func(clientID, remoteAddr string, c net.Conn) {
		started <- struct{}{}
		<-block
		_ = c.Close()
	}

	s := &Session{ClientID: "u1", ClientKind: "user", mux: srv, closed: make(chan struct{})}
	go m.acceptUserStreams(s)

	if _, err := cli.OpenStream(); err != nil {
		t.Fatalf("打开第一条数据流失败: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("第一条数据流未进入处理")
	}

	if _, err := cli.OpenStream(); err != nil {
		t.Fatalf("打开第二条数据流失败: %v", err)
	}
	waitForLog(t, buf, "并发数据流已达上限", 2*time.Second)

	close(block)
	s.closeWithReason("测试结束")
}
