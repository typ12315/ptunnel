// PortTunnel 服务端入口。
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"ptunnel/internal/audit"
	"ptunnel/internal/auth"
	"ptunnel/internal/config"
	"ptunnel/internal/httpx"
	"ptunnel/internal/pki"
	"ptunnel/internal/release"
	"ptunnel/internal/server/api"
	"ptunnel/internal/server/clientmgr"
	"ptunnel/internal/server/portmgr"
	"ptunnel/internal/server/proxy"
	"ptunnel/internal/sqllog"
	"ptunnel/internal/store"
	"ptunnel/internal/tunnel"
)

var version = "dev"

func main() {
	var cfgPath string
	var resetPwd string
	flag.StringVar(&cfgPath, "c", "server.yaml", "配置文件路径")
	flag.StringVar(&resetPwd, "reset-password", "", "重置管理员口令后退出（需配合 -c 指定配置）")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if resetPwd != "" {
		if err := resetAdminPassword(cfgPath, resetPwd, logger); err != nil {
			logger.Error("重置口令失败", "err", err)
			os.Exit(1)
		}
		return
	}

	if err := run(cfgPath, logger); err != nil {
		logger.Error("服务端启动失败", "err", err)
		os.Exit(1)
	}
}

// resetAdminPassword 用于忘记管理口令时离线重置（需停止服务端后执行）。
func resetAdminPassword(cfgPath, password string, logger *slog.Logger) error {
	if len(password) < 8 {
		return fmt.Errorf("新口令至少 8 位")
	}
	cfg, err := config.LoadServer(cfgPath)
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	username := os.Getenv("PTUNNEL_ADMIN_USER")
	if username == "" {
		username = "admin"
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	user, err := st.GetUserByName(username)
	if err != nil {
		return err
	}
	if user == nil {
		if err := st.CreateUser(username, hash, "admin"); err != nil {
			return err
		}
	} else if err := st.UpdateUserPassword(username, hash); err != nil {
		return err
	}
	logger.Info("管理员口令已重置，请重启服务端", "username", username)
	return nil
}

func run(cfgPath string, logger *slog.Logger) error {
	cfg, err := config.LoadServer(cfgPath)
	if err != nil {
		return err
	}
	// 管理面恒以 HTTPS 提供（启动时自动生成/加载管理证书），因此跨域白名单按
	// 生产环境（production=true）校验：拒绝 "*"、非 http(s)、空项，以及非回环的
	// 明文 http 来源。放在服务端启动路径而非 config.Validate，避免 config 包
	// 传递依赖 gin，进而污染 ptunnel-client / ptunnel-user 二进制。
	if err := httpx.ValidateCORSOrigins(cfg.Server.CORSAllowedOrigins, true); err != nil {
		return fmt.Errorf("server.cors_allowed_origins 非法: %w", err)
	}
	if err := os.MkdirAll(cfg.Storage.DataDir, 0o750); err != nil {
		return err
	}

	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	logger.Info("数据库已就绪", "driver", st.Driver())

	if err := bootstrapAdmin(st, logger); err != nil {
		return err
	}
	applySettingOverrides(st, cfg, logger)

	ca, err := pki.LoadOrCreateCA(cfg.Storage.DataDir)
	if err != nil {
		return fmt.Errorf("初始化 CA 失败: %w", err)
	}
	tunnelCert, err := ca.EnsureServerCert(cfg.Storage.DataDir, "tunnel", cfg.Server.TunnelCertHosts, 3*365*24*time.Hour)
	if err != nil {
		return fmt.Errorf("生成隧道证书失败: %w", err)
	}
	adminHosts := append([]string{"localhost", "127.0.0.1"}, cfg.Server.TunnelCertHosts...)
	adminCert, err := ca.EnsureServerCert(cfg.Storage.DataDir, "admin", adminHosts, 3*365*24*time.Hour)
	if err != nil {
		return fmt.Errorf("生成管理面证书失败: %w", err)
	}

	// 清理上次残留状态
	st.ResetProxyStates()
	if n, err := st.MarkUnclean(); err == nil && n > 0 {
		logger.Info("已收尾悬挂的连接审计记录", "count", n)
	}

	aw := audit.NewWriter(st, audit.Config{
		Mode:          cfg.Audit.ConnLogMode,
		SampleRate:    cfg.Audit.ConnLogSampleRate,
		QueueSize:     cfg.Audit.ConnLogQueueSize,
		RetentionDays: cfg.Audit.ConnLogRetention,
		MACLookup:     cfg.Audit.MACLookup,
	}, logger)
	aw.Start()
	defer aw.Close()

	// SQL 语句审计（本地文件，按天分割 + gzip）
	var sqlw *sqllog.Writer
	if cfg.Audit.SQLLogEnabled {
		sqlw, err = sqllog.NewWriter(cfg.Audit.SQLLogDir, cfg.Audit.SQLLogRetentionDays, logger)
		if err != nil {
			return err
		}
		sqlw.Start()
		defer sqlw.Close()
		logger.Info("SQL 语句审计已启用", "dir", cfg.Audit.SQLLogDir, "retention_days", cfg.Audit.SQLLogRetentionDays)
	}

	mgr := clientmgr.New(st, logger, clientmgr.Options{
		Heartbeat:         cfg.Tunnel.Heartbeat.D(),
		IdleTimeout:       cfg.Tunnel.IdleTimeout.D(),
		HandshakeTimeout:  cfg.Tunnel.HandshakeTimeout.D(),
		MaxStreams:        cfg.Tunnel.MaxStreams,
		MaxConnsPerClient: cfg.Tunnel.MaxConnsPerClient,
		AutoApprove:       cfg.Tunnel.AutoApproveLocal,
		PublicBind:        cfg.Server.PublicBind,
		DefaultMaxConns:   cfg.Tunnel.MaxConnsPerProxy,
	})
	ph := proxy.New(mgr, st, aw, sqlw, logger, cfg.Tunnel.MaxConnsPerProxy, cfg.Audit.SQLStatementMaxLen, cfg.Audit.MACLookup, cfg.Tunnel.HalfCloseGrace.D())
	ports := portmgr.New(ph.PortHandler, func(s portmgr.State) {
		st.SetProxyState(s.ProxyID, s.State, s.Msg)
	})

	sessKey, err := auth.LoadOrCreateKey(st.GetSetting, st.SetSetting)
	if err != nil {
		return fmt.Errorf("加载会话密钥失败: %w", err)
	}
	sessMgr := auth.NewSessionManager(sessKey, cfg.Auth.SessionTTL.D())
	rel, err := release.New(st, filepath.Join(cfg.Storage.DataDir, "releases"))
	if err != nil {
		return fmt.Errorf("初始化升级包目录失败: %w", err)
	}
	apiSrv := api.New(cfg, st, mgr, ports, ph, aw, sqlw, sessMgr, ca, rel, logger, version)

	// 客户端本地登记并自动通过审批后，需要重建端口监听
	mgr.OnProxiesRegistered = apiSrv.SyncPorts
	// 用户端主动打开的数据流交由管理面校验授权并复用现有转发逻辑
	mgr.UserStream = apiSrv.HandleUserStream
	apiSrv.SyncPorts()

	// 审计保留清理
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go aw.RunRetention(ctx)

	// 隧道端口：同时承载 mTLS 隧道与注册接口（按 ALPN 分流）
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{tunnelCert},
		// 强制 TLS 1.3：1.2 下服务端证书是明文，证书主体会随抓包外泄。
		MinVersion: tls.VersionTLS13,
		ClientAuth: tls.VerifyClientCertIfGiven,
		ClientCAs:  ca.Pool,
		NextProtos: []string{tunnel.ALPN, tunnel.ALPNLegacy, "http/1.1"},
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return nil // 注册接口允许无客户端证书
			}
			leaf, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return err
			}
			cl, err := st.GetClientByCertSerial(pki.SerialOf(leaf))
			if err != nil {
				return err
			}
			if cl == nil {
				return fmt.Errorf("客户端证书未登记或已轮换")
			}
			if cl.RevokedAt != nil {
				return fmt.Errorf("客户端证书已吊销")
			}
			if !cl.Enabled {
				return fmt.Errorf("客户端已禁用")
			}
			return nil
		},
	}
	ln, err := net.Listen("tcp", cfg.Server.TunnelAddr)
	if err != nil {
		return fmt.Errorf("监听隧道端口失败: %w", err)
	}
	al := newALPNListener(tls.NewListener(ln, tlsCfg), func(c net.Conn) {
		if err := mgr.Attach(c); err != nil {
			logger.Warn("隧道会话结束", "err", err, "remote", c.RemoteAddr().String())
			_ = c.Close()
		}
	}, logger)
	tunnelHTTP := &http.Server{Handler: apiSrv.ClientHandler(), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		if err := tunnelHTTP.Serve(al); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("隧道端口服务异常", "err", err)
		}
	}()
	logger.Info("隧道端口已监听", "addr", cfg.Server.TunnelAddr, "alpn", tunnel.ALPN)

	// 管理面 HTTPS。
	// 超时取值依据（已核对 api/web 处理器，未发现 SSE / WebSocket 等无限长连接）：
	//   - ReadHeaderTimeout 15s：限制慢速请求头（slowloris）。
	//   - ReadTimeout 5min：/releases 单包上传上限 200MB，过短的读超时会截断慢速上传，故放宽。
	//   - WriteTimeout 关闭（0）：/export/connections.csv 通过 c.Writer.Flush() 流式分页导出，
	//     最多 10 万行，固定写超时可能把大导出拦腰截断；长连接改由 IdleTimeout 回收。
	//   - IdleTimeout 120s：限制 keep-alive 空闲连接，避免连接被长期占用。
	adminSrv := &http.Server{
		Addr:              cfg.Server.AdminAddr,
		Handler:           apiSrv.Handler(),
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{adminCert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      0,
		IdleTimeout:       120 * time.Second,
	}
	adminErr := make(chan error, 1)
	go func() {
		logger.Info("管理面已启动", "addr", cfg.Server.AdminAddr, "url", "https://"+displayAddr(cfg.Server.AdminAddr))
		if err := adminSrv.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			adminErr <- err
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)

	// 可选的 pprof 调试端口（默认关闭，建议只监听内网/本机）
	var pprofSrv *http.Server
	if addr := cfg.Server.PProfAddr; addr != "" {
		pprofSrv = &http.Server{Addr: addr, Handler: http.DefaultServeMux, ReadHeaderTimeout: 10 * time.Second}
		go func() {
			logger.Warn("pprof 调试端口已启动，请仅在内网或本机开放", "addr", addr)
			if err := pprofSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("pprof 服务异常退出", "err", err)
			}
		}()
	}

	select {
	case s := <-sig:
		logger.Info("收到退出信号", "signal", s.String())
	case err := <-adminErr:
		logger.Error("管理面异常退出", "err", err)
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()

	// 1) 先停止接受新连接：关闭管理面与隧道监听；已建立的长连接不受监听关闭影响。
	//    Shutdown 会立即关闭监听器，再等待各自在途的 HTTP 请求结束。
	_ = adminSrv.Shutdown(shutdownCtx)
	if pprofSrv != nil {
		_ = pprofSrv.Shutdown(shutdownCtx)
	}
	_ = tunnelHTTP.Shutdown(shutdownCtx)

	// 2) 通知全部隧道客户端服务端即将下线（客户端收到后主动断开并择机重连）。
	mgr.KickAll(5)

	// 3) 有界等待在途隧道处理协程（TLS 握手 + mgr.Attach）收尾，最多 10s。
	//    即使个别处理协程因对端无响应而阻塞，超时也会继续关机，绝不可能无限挂起。
	drainCtx, drainCancel := context.WithTimeout(context.Background(), tunnelDrainTimeout)
	al.Wait(drainCtx)
	drainCancel()

	// 4) 关闭代理端口监听；defer 中的 audit.Writer.Close 会在函数返回后刷盘剩余审计。
	ports.CloseAll()
	cancel()
	logger.Info("服务端已退出")
	return nil
}

// applySettingOverrides 用管理台持久化的设置覆盖配置文件中的可调项（重启后生效）。
func applySettingOverrides(st *store.Store, cfg *config.ServerConfig, logger *slog.Logger) {
	if v := st.GetSetting("conn_log_mode", ""); v == "full" || v == "sample" || v == "off" {
		if v != cfg.Audit.ConnLogMode {
			logger.Info("应用管理台设置", "conn_log_mode", cfg.Audit.ConnLogMode+" -> "+v)
		}
		cfg.Audit.ConnLogMode = v
	}
	if v := st.GetSetting("conn_log_retention_days", ""); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.Audit.ConnLogRetention = n
		}
	}
}

// openStore 按配置打开本地 SQLite 或 MySQL。
func openStore(cfg *config.ServerConfig) (*store.Store, error) {
	return store.Open(store.Options{
		Driver:          cfg.Storage.Driver,
		SQLitePath:      cfg.Storage.SQLitePath,
		DSN:             cfg.Storage.MySQL.DSN,
		MaxOpenConns:    cfg.Storage.MySQL.MaxOpenConns,
		MaxIdleConns:    cfg.Storage.MySQL.MaxIdleConns,
		ConnMaxLifetime: cfg.Storage.MySQL.ConnMaxLifetime.D(),
	})
}

func bootstrapAdmin(st *store.Store, logger *slog.Logger) error {
	n, err := st.CountUsers()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	username := os.Getenv("PTUNNEL_ADMIN_USER")
	if username == "" {
		username = "admin"
	}
	password := os.Getenv("PTUNNEL_ADMIN_PASSWORD")
	generated := false
	if password == "" {
		password = auth.RandomToken()[:12]
		generated = true
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if err := st.CreateUser(username, hash, "admin"); err != nil {
		return err
	}
	if generated {
		logger.Warn("已创建初始管理员账号，请尽快登录修改口令", "username", username, "password", password)
	} else {
		logger.Info("已创建初始管理员账号", "username", username)
	}
	return nil
}

func displayAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

const (
	// handshakeTimeout 单条 TLS 握手的最长耗时，防止慢速握手长期占用并发名额。
	handshakeTimeout = 15 * time.Second
	// maxConcurrentHandshakes 同时进行的 TLS 握手上限，避免慢客户端拖垮 accept 循环。
	maxConcurrentHandshakes = 64
	// tunnelDrainTimeout 关机时等待在途隧道处理协程退出的硬上限。
	tunnelDrainTimeout = 10 * time.Second
)

// alpnListener 按 ALPN 分流：隧道连接交给回调处理，其余（HTTP/1.1）交给 HTTP 服务器。
//
// 与原实现相比，TLS 握手已从 Accept 调用链中移出，改由独立协程配合并发信号量执行：
// 单条连接握手再慢也不会阻塞新连接接入（消除 slowloris），且并发握手数受 sem 严格限制，
// 超额时立即关闭该连接并计数，不会无界增长 goroutine。
type alpnListener struct {
	inner    net.Listener
	onTunnel func(net.Conn)
	log      *slog.Logger

	sem    chan struct{} // 并发握手信号量
	httpCh chan net.Conn // 握手完成且非隧道的连接交给 HTTP 服务
	errCh  chan struct{} // accept 循环退出信号
	err    error         // accept 循环的退出原因（errCh 关闭前写入）

	closed    chan struct{}
	closeOnce sync.Once

	acceptDone chan struct{}  // accept 循环退出后关闭
	wg         sync.WaitGroup // 跟踪握手及隧道处理协程
	overloaded atomic.Int64   // 因握手并发超限被丢弃的连接数
}

func newALPNListener(inner net.Listener, onTunnel func(net.Conn), logger *slog.Logger) *alpnListener {
	l := &alpnListener{
		inner:      inner,
		onTunnel:   onTunnel,
		log:        logger,
		sem:        make(chan struct{}, maxConcurrentHandshakes),
		httpCh:     make(chan net.Conn, 16),
		errCh:      make(chan struct{}),
		closed:     make(chan struct{}),
		acceptDone: make(chan struct{}),
	}
	go l.acceptLoop()
	return l
}

// acceptLoop 只负责接受裸连接并投递握手任务，自身绝不做握手，因此不会被单个客户端拖住。
func (l *alpnListener) acceptLoop() {
	defer close(l.acceptDone)
	for {
		c, err := l.inner.Accept()
		if err != nil {
			l.err = err
			close(l.errCh)
			return
		}
		tc, ok := c.(*tls.Conn)
		if !ok {
			_ = c.Close()
			continue
		}
		// 抢占握手名额；已满则立即关闭并计数，绝不阻塞 accept。
		select {
		case l.sem <- struct{}{}:
		default:
			n := l.overloaded.Add(1)
			if n == 1 || n%1000 == 0 {
				l.log.Warn("隧道握手并发已达上限，立即关闭新连接",
					"limit", cap(l.sem), "remote", c.RemoteAddr().String(), "overloaded_total", n)
			}
			_ = tc.Close()
			continue
		}
		l.wg.Add(1)
		go l.handshake(tc)
	}
}

// handshake 在独立协程内完成 TLS 握手与 ALPN 分流；隧道会话在此阻塞直到结束，由 wg 跟踪。
func (l *alpnListener) handshake(tc *tls.Conn) {
	defer l.wg.Done()

	_ = tc.SetDeadline(time.Now().Add(handshakeTimeout))
	err := tc.Handshake()
	// 握手结束立即释放并发名额；隧道会话本身不受握手并发上限约束。
	<-l.sem
	if err != nil {
		_ = tc.Close()
		return
	}
	_ = tc.SetDeadline(time.Time{})

	state := tc.ConnectionState()
	if tunnel.IsTunnelALPN(state.NegotiatedProtocol) {
		if len(state.PeerCertificates) == 0 {
			_ = tc.Close()
			return
		}
		l.onTunnel(tc) // 阻塞直到会话结束（保持原有行为）
		return
	}
	// 非隧道连接（注册/续期/升级包下载）交由 HTTP 服务处理；监听关闭时直接关连接。
	select {
	case l.httpCh <- tc:
	case <-l.closed:
		_ = tc.Close()
	}
}

// Addr 返回底层监听地址，满足 net.Listener 接口。
func (l *alpnListener) Addr() net.Addr { return l.inner.Addr() }

// Accept 只从已完成握手的连接里取非隧道连接返回给 HTTP 服务。
func (l *alpnListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.httpCh:
		return c, nil
	case <-l.errCh:
		if l.err != nil {
			return nil, l.err
		}
		return nil, net.ErrClosed
	}
}

// Close 关闭底层监听并通知所有在途协程退出；可安全重复调用。
func (l *alpnListener) Close() error {
	l.closeOnce.Do(func() { close(l.closed) })
	return l.inner.Close()
}

// Wait 有界等待所有在途握手与隧道处理协程退出。
//
// 先等 accept 循环退出，确保不再有新的 wg.Add，避免与 WaitGroup.Wait 竞态；
// 随后在 ctx 截止前等待 wg 归零。即使个别协程阻塞，最多等到 ctx 到期即返回。
func (l *alpnListener) Wait(ctx context.Context) {
	select {
	case <-l.acceptDone:
	case <-ctx.Done():
		return
	}
	done := make(chan struct{})
	go func() {
		l.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
