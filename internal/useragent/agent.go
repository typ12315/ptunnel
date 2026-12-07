// Package useragent 实现用户端：注册、维持隧道、把被授权的服务端代理映射到本机回环端口。
package useragent

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"

	"ptunnel/internal/config"
	"ptunnel/internal/selfupdate"
	"ptunnel/internal/tunnel"
)

// 用户端连接状态。
const (
	StateUnconfigured = "unconfigured"
	StateRegistering  = "registering"
	StateConnecting   = "connecting"
	StateConnected    = "connected"
	StateDisconnected = "disconnected"
)

// localBindHost 用户端本地监听地址，安全约束要求只能监听回环，不提供配置项。
const localBindHost = "127.0.0.1"

// Event 控制台展示的一条事件。
type Event struct {
	Seq     int64     `json:"seq"`
	Time    time.Time `json:"time"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

// Mapping 一个代理到本地端口的映射。
type Mapping struct {
	ProxyID    string `json:"proxy_id"`
	Name       string `json:"name"`
	RemotePort int    `json:"remote_port"`
	LocalAddr  string `json:"local_addr"`
	Fixed      bool   `json:"fixed"`
	// Changed 表示本次启动后端口发生变化（原端口被占用后重新分配），控制台会高亮提示。
	Changed bool   `json:"changed"`
	Error   string `json:"error,omitempty"`
}

// Status 用户端运行状态快照。
type Status struct {
	Configured bool      `json:"configured"`
	State      string    `json:"state"`
	Server     string    `json:"server"`
	Name       string    `json:"name"`
	ClientID   string    `json:"client_id"`
	Version    string    `json:"version"`
	LastError  string    `json:"last_error,omitempty"`
	Mappings   []Mapping `json:"mappings"`
}

// mapping 运行中的本地监听。
type mapping struct {
	grant     tunnel.UserGrant
	ln        net.Listener
	localAddr string
	fixed     bool
	changed   bool
	errMsg    string

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
}

// track 登记活动本地连接；映射已关闭时返回 false。
func (m *mapping) track(c net.Conn) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	if m.conns == nil {
		m.conns = map[net.Conn]struct{}{}
	}
	m.conns[c] = struct{}{}
	return true
}

func (m *mapping) untrack(c net.Conn) {
	m.mu.Lock()
	delete(m.conns, c)
	m.mu.Unlock()
}

// stop 关闭监听并断开所有活动连接（撤销授权时立即生效）。
func (m *mapping) stop() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	ln := m.ln
	targets := make([]net.Conn, 0, len(m.conns))
	for c := range m.conns {
		targets = append(targets, c)
	}
	m.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range targets {
		_ = c.Close()
	}
}

// Agent 用户端运行时。
type Agent struct {
	cfgPath string
	log     *slog.Logger
	version string

	mu       sync.Mutex
	cfg      *config.UserConfig
	state    string
	lastErr  string
	clientID string
	mappings map[string]*mapping
	conn     net.Conn
	ctrl     *tunnel.Control
	events   []Event
	seq      int64

	upgrading atomic.Bool

	reload chan struct{}
}

// New 创建用户端（配置文件不存在时使用默认配置）。
func New(cfgPath string, logger *slog.Logger, version string) (*Agent, error) {
	cfg, err := config.LoadUser(cfgPath)
	if err != nil {
		return nil, err
	}
	a := &Agent{
		cfgPath:  cfgPath,
		log:      logger,
		version:  version,
		cfg:      cfg,
		state:    StateUnconfigured,
		mappings: map[string]*mapping{},
		reload:   make(chan struct{}, 1),
	}
	// 已有证书时直接回填客户端 ID，避免重启后界面上 ID 为空
	a.clientID = certCommonName(cfg.Server.Cert)
	if strings.TrimSpace(cfg.Server.Addr) != "" {
		a.state = StateDisconnected
	}
	return a, nil
}

// Run 启动用户端并持续重连，直到 ctx 取消。
func (a *Agent) Run(ctx context.Context) {
	// 尽力清理上次升级遗留的临时文件（Windows 可能仍短暂占用）
	if exe, err := executablePath(); err == nil {
		selfupdate.CleanupOld(exe, a.log)
	}
	backoff := a.snapshotCfg().Tunnel.ReconnectMin.D()
	if backoff <= 0 {
		backoff = time.Second
	}
	minBackoff := backoff
	maxBackoff := a.snapshotCfg().Tunnel.ReconnectMax.D()
	if maxBackoff < backoff {
		maxBackoff = 30 * time.Second
	}

	waitRetry := func(d time.Duration) bool {
		jitter := time.Duration(rand.Int63n(int64(d)/5 + 1))
		select {
		case <-ctx.Done():
			return false
		case <-a.reload:
			return true
		case <-time.After(d + jitter):
			return true
		}
	}

	for {
		if ctx.Err() != nil {
			return
		}
		cfg := a.snapshotCfg()
		if strings.TrimSpace(cfg.Server.Addr) == "" {
			a.setState(StateUnconfigured, "")
			if !waitRetry(2 * time.Second) {
				return
			}
			continue
		}
		if err := config.ValidateUserAddr(cfg.Server.Addr); err != nil {
			a.setState(StateDisconnected, err.Error())
			if !waitRetry(5 * time.Second) {
				return
			}
			continue
		}
		if err := a.ensureCert(cfg); err != nil {
			a.setState(StateDisconnected, err.Error())
			a.addEvent("warn", "证书准备失败: "+err.Error())
			a.log.Warn("用户端证书准备失败", "err", err)
			if !waitRetry(backoff) {
				return
			}
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			continue
		}

		started := time.Now()
		err := a.session(ctx, cfg)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			a.setState(StateDisconnected, err.Error())
			a.addEvent("warn", "连接中断: "+err.Error())
			a.log.Warn("用户端隧道中断", "err", err, "retry_in", backoff.String())
		}
		if time.Since(started) > time.Minute {
			backoff = minBackoff
		}
		if !waitRetry(backoff) {
			return
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (a *Agent) session(ctx context.Context, cfg *config.UserConfig) error {
	tlsCfg, err := a.tunnelTLSConfig(cfg)
	if err != nil {
		return err
	}
	a.setState(StateConnecting, "")
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", cfg.Server.Addr, tlsCfg)
	if err != nil {
		return fmt.Errorf("连接服务端失败: %w", err)
	}
	defer conn.Close()
	if got := conn.ConnectionState().NegotiatedProtocol; !tunnel.IsTunnelALPN(got) {
		return fmt.Errorf("服务端 ALPN 不匹配: %q", got)
	}
	a.setConn(conn)
	defer a.clearConn(conn)

	muxCfg := yamux.DefaultConfig()
	muxCfg.EnableKeepAlive = false
	muxCfg.LogOutput = discard{}
	muxCfg.MaxStreamWindowSize = 512 * 1024
	sess, err := yamux.Client(conn, muxCfg)
	if err != nil {
		return fmt.Errorf("创建多路复用会话失败: %w", err)
	}
	defer sess.Close()
	// 会话结束（含被踢、断网）后本地监听随会话一并收回
	defer a.closeAllMappings()

	ctrlStream, err := sess.OpenStream()
	if err != nil {
		return fmt.Errorf("打开控制流失败: %w", err)
	}
	ctrl := tunnel.NewControl(ctrlStream)
	a.setCtrl(ctrl)
	defer a.clearCtrl(ctrl)
	hello := tunnel.Hello{
		Version: a.version,
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
		Role:    "user",
	}
	if err := ctrl.Send(tunnel.MsgHello, hello); err != nil {
		return err
	}

	hb := cfg.Tunnel.Heartbeat.D()
	if hb <= 0 {
		hb = 15 * time.Second
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		_ = ctrl.SetDeadline(time.Now().Add(hb * 4))
		msgType, payload, err := ctrl.Receive()
		if err != nil {
			return err
		}
		switch msgType {
		case tunnel.MsgHelloAck:
			a.setState(StateConnected, "")
			a.addEvent("info", "已连接服务端 "+cfg.Server.Addr)
			a.log.Info("用户端已连接", "server", cfg.Server.Addr)
		case tunnel.MsgUserGrants:
			var ug tunnel.UserGrants
			if err := json.Unmarshal(payload, &ug); err != nil {
				continue
			}
			a.applyGrants(cfg, sess, ug.Grants)
		case tunnel.MsgPing:
			var p tunnel.Ping
			_ = json.Unmarshal(payload, &p)
			_ = ctrl.Send(tunnel.MsgPong, tunnel.Pong{Seq: p.Seq, TS: time.Now().UnixMilli()})
		case tunnel.MsgKick:
			var k tunnel.Kick
			_ = json.Unmarshal(payload, &k)
			return fmt.Errorf("被服务端断开: %s", k.Reason)
		case tunnel.MsgUpgrade:
			var u tunnel.Upgrade
			if err := json.Unmarshal(payload, &u); err != nil {
				continue
			}
			a.log.Info("收到升级指令", "version", u.Version, "arch", u.Arch, "size", u.Size)
			go a.handleUpgrade(ctrl, u)
		case tunnel.MsgServerShutdown:
			return fmt.Errorf("服务端正在关闭")
		}
	}
}

// applyGrants 按服务端下发的全量授权调整本地监听。
func (a *Agent) applyGrants(cfg *config.UserConfig, sess *yamux.Session, grants []tunnel.UserGrant) {
	desired := make(map[string]tunnel.UserGrant, len(grants))
	for _, g := range grants {
		if g.ProxyID == "" {
			continue
		}
		desired[g.ProxyID] = g
	}

	a.mu.Lock()
	removed := make([]*mapping, 0)
	for id, m := range a.mappings {
		if _, ok := desired[id]; ok {
			continue
		}
		delete(a.mappings, id)
		removed = append(removed, m)
	}
	existing := make(map[string]*mapping, len(a.mappings))
	for id, m := range a.mappings {
		existing[id] = m
	}
	a.mu.Unlock()
	for _, m := range removed {
		m.stop()
		if m.errMsg == "" {
			a.addEvent("info", "授权已撤销，已关闭 "+m.grant.Name+" → "+m.localAddr)
		}
	}

	for _, g := range desired {
		if m, ok := existing[g.ProxyID]; ok && m.ln != nil {
			a.mu.Lock()
			m.grant = g
			a.mu.Unlock()
			continue
		}
		if m, ok := existing[g.ProxyID]; ok {
			// 上一次因端口占用等原因失败，重试
			m.stop()
			a.mu.Lock()
			delete(a.mappings, g.ProxyID)
			a.mu.Unlock()
		}
		a.startMapping(cfg, sess, g)
	}
}

// startMapping 为一个授权代理启动本地监听。
// 优先复用配置文件里记住的端口；自动端口被占用时改选空闲端口并回写配置。
func (a *Agent) startMapping(cfg *config.UserConfig, sess *yamux.Session, g tunnel.UserGrant) {
	saved, hasSaved, auto := rememberedPortFor(cfg, g)
	var (
		ln      net.Listener
		err     error
		changed bool
	)
	if hasSaved {
		ln, err = net.Listen("tcp", net.JoinHostPort(localBindHost, strconv.Itoa(saved)))
		if err != nil {
			if !auto {
				// 手工固定端口不擅自变更，避免使用方配置静默失效
				m := &mapping{grant: g, fixed: true, errMsg: err.Error()}
				a.mu.Lock()
				a.mappings[g.ProxyID] = m
				a.mu.Unlock()
				a.addEvent("warn", fmt.Sprintf("%s 固定端口 %d 监听失败: %v", g.Name, saved, err))
				return
			}
			changed = true
			a.addEvent("warn", fmt.Sprintf("%s 原端口 %d 已被占用，正在重新分配", g.Name, saved))
			ln = nil
		}
	}
	if ln == nil {
		ln, err = net.Listen("tcp", net.JoinHostPort(localBindHost, "0"))
		if err != nil {
			m := &mapping{grant: g, errMsg: err.Error()}
			a.mu.Lock()
			a.mappings[g.ProxyID] = m
			a.mu.Unlock()
			a.addEvent("warn", fmt.Sprintf("%s 本地端口监听失败: %v", g.Name, err))
			return
		}
		if port, ok := ln.Addr().(*net.TCPAddr); ok {
			a.rememberPort(g, port.Port)
		}
	}
	m := &mapping{grant: g, fixed: hasSaved && !auto, changed: changed}
	m.ln = ln
	m.localAddr = ln.Addr().String()
	a.mu.Lock()
	a.mappings[g.ProxyID] = m
	a.mu.Unlock()
	a.addEvent("info", fmt.Sprintf("已映射 %s → %s", g.Name, m.localAddr))
	a.log.Info("本地映射已建立", "proxy", g.Name, "local", m.localAddr, "remote_port", g.RemotePort, "fixed", m.fixed, "changed", changed)

	go a.serve(cfg, sess, m)
}

// rememberPort 把自动分配的本地端口写回配置文件，下次启动优先复用。
func (a *Agent) rememberPort(g tunnel.UserGrant, port int) {
	a.mu.Lock()
	ports := make([]config.UserFixedPort, 0, len(a.cfg.Listen.Ports)+1)
	for _, p := range a.cfg.Listen.Ports {
		if p.Proxy == g.ProxyID || p.Proxy == g.Name {
			continue
		}
		ports = append(ports, p)
	}
	ports = append(ports, config.UserFixedPort{Proxy: g.ProxyID, LocalPort: port, Auto: true})
	a.cfg.Listen.Ports = ports
	dup := *a.cfg
	a.mu.Unlock()
	if err := config.SaveUser(a.cfgPath, &dup); err != nil {
		a.log.Warn("保存本地端口失败", "proxy", g.Name, "port", port, "err", err)
		return
	}
	a.log.Info("已记住本地端口", "proxy", g.Name, "port", port)
}

// serve 接受本地连接并转发到服务端。
func (a *Agent) serve(cfg *config.UserConfig, sess *yamux.Session, m *mapping) {
	for {
		c, err := m.ln.Accept()
		if err != nil {
			return
		}
		go a.handleLocalConn(cfg, sess, m, c)
	}
}

func (a *Agent) handleLocalConn(cfg *config.UserConfig, sess *yamux.Session, m *mapping, c net.Conn) {
	defer c.Close()
	if !m.track(c) {
		return
	}
	defer m.untrack(c)

	stream, err := sess.OpenStream()
	if err != nil {
		a.addEvent("warn", "打开隧道流失败: "+err.Error())
		return
	}
	defer stream.Close()

	_ = stream.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := tunnel.WriteStreamHeader(stream, m.grant.ProxyID, c.RemoteAddr().String()); err != nil {
		return
	}
	_ = stream.SetWriteDeadline(time.Time{})

	bridge(c, stream, cfg.Tunnel.HalfCloseGrace.D())
}

// bridge 双向复制并处理半关闭。
func bridge(local, remote net.Conn, grace time.Duration) {
	var once sync.Once
	closeAll := func() {
		once.Do(func() {
			_ = local.Close()
			_ = remote.Close()
		})
	}
	ch := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(remote, local)
		if cw, ok := remote.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		ch <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(local, remote)
		if cw, ok := local.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		ch <- struct{}{}
	}()
	<-ch
	select {
	case <-ch:
	case <-time.After(grace):
	}
	closeAll()
}

func (a *Agent) closeAllMappings() {
	a.mu.Lock()
	list := make([]*mapping, 0, len(a.mappings))
	for _, m := range a.mappings {
		list = append(list, m)
	}
	a.mappings = map[string]*mapping{}
	a.mu.Unlock()
	for _, m := range list {
		m.stop()
	}
}

// rememberedPortFor 返回配置文件里为该代理记住的本地端口及是否为自动记录。
func rememberedPortFor(cfg *config.UserConfig, g tunnel.UserGrant) (port int, ok bool, auto bool) {
	for _, p := range cfg.Listen.Ports {
		if p.LocalPort <= 0 {
			continue
		}
		if p.Proxy == g.ProxyID || p.Proxy == g.Name {
			return p.LocalPort, true, p.Auto
		}
	}
	return 0, false, false
}

func (a *Agent) tunnelTLSConfig(cfg *config.UserConfig) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(cfg.Server.Cert, cfg.Server.Key)
	if err != nil {
		return nil, fmt.Errorf("加载用户端证书失败: %w", err)
	}
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{tunnel.ALPN, tunnel.ALPNLegacy},
	}
	host, _, _ := net.SplitHostPort(cfg.Server.Addr)
	tlsCfg.ServerName = host
	if pool, err := loadUserPool(cfg.Server.CA); err == nil {
		tlsCfg.RootCAs = pool
	} else {
		tlsCfg.InsecureSkipVerify = true
		a.log.Warn("未找到 CA 证书，隧道连接跳过服务端校验")
	}
	return tlsCfg, nil
}

func (a *Agent) setConn(c net.Conn) {
	a.mu.Lock()
	a.conn = c
	a.mu.Unlock()
}

func (a *Agent) clearConn(c net.Conn) {
	a.mu.Lock()
	if a.conn == c {
		a.conn = nil
	}
	a.mu.Unlock()
}

// setCtrl 登记当前会话的控制流，供在线升级回报结果时使用。
func (a *Agent) setCtrl(c *tunnel.Control) {
	a.mu.Lock()
	a.ctrl = c
	a.mu.Unlock()
}

// clearCtrl 在会话结束时撤销控制流登记，避免升级协程向已关闭的连接写入。
func (a *Agent) clearCtrl(c *tunnel.Control) {
	a.mu.Lock()
	if a.ctrl == c {
		a.ctrl = nil
	}
	a.mu.Unlock()
}

// currentCtrl 返回当前会话的控制流；没有活动会话时返回 nil。
func (a *Agent) currentCtrl() *tunnel.Control {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ctrl
}

func (a *Agent) setState(state, lastErr string) {
	a.mu.Lock()
	a.state = state
	a.lastErr = lastErr
	a.mu.Unlock()
}

func (a *Agent) setClientID(id string) {
	a.mu.Lock()
	a.clientID = id
	a.mu.Unlock()
}

func (a *Agent) addEvent(level, msg string) {
	a.mu.Lock()
	a.seq++
	a.events = append(a.events, Event{Seq: a.seq, Time: time.Now(), Level: level, Message: msg})
	if len(a.events) > 300 {
		a.events = a.events[len(a.events)-300:]
	}
	a.mu.Unlock()
}

// Events 返回序号大于 after 的事件。
func (a *Agent) Events(after int64) []Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Event, 0, 16)
	for _, e := range a.events {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out
}

// Status 返回当前状态快照。
func (a *Agent) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := Status{
		Configured: strings.TrimSpace(a.cfg.Server.Addr) != "",
		State:      a.state,
		Server:     a.cfg.Server.Addr,
		Name:       a.cfg.Server.Name,
		ClientID:   a.clientID,
		Version:    a.version,
		LastError:  a.lastErr,
		Mappings:   make([]Mapping, 0, len(a.mappings)),
	}
	for _, m := range a.mappings {
		st.Mappings = append(st.Mappings, Mapping{
			ProxyID:    m.grant.ProxyID,
			Name:       m.grant.Name,
			RemotePort: m.grant.RemotePort,
			LocalAddr:  m.localAddr,
			Fixed:      m.fixed,
			Changed:    m.changed,
			Error:      m.errMsg,
		})
	}
	sort.Slice(st.Mappings, func(i, j int) bool {
		if st.Mappings[i].Name != st.Mappings[j].Name {
			return st.Mappings[i].Name < st.Mappings[j].Name
		}
		return st.Mappings[i].RemotePort < st.Mappings[j].RemotePort
	})
	return st
}

// ApplyConfig 保存服务端地址 / 令牌 / 名称并重新连接。服务端地址变化时清除旧证书。
func (a *Agent) ApplyConfig(serverAddr, token, name string) error {
	addr := strings.TrimSpace(serverAddr)
	token = strings.TrimSpace(token)
	name = strings.TrimSpace(name)
	if err := config.ValidateUserAddr(addr); err != nil {
		return err
	}
	a.mu.Lock()
	oldAddr := a.cfg.Server.Addr
	a.cfg.Server.Addr = addr
	if name != "" {
		a.cfg.Server.Name = name
	}
	if token != "" {
		a.cfg.Server.EnrollToken = token
	}
	dup := *a.cfg
	a.mu.Unlock()

	if err := config.SaveUser(a.cfgPath, &dup); err != nil {
		return fmt.Errorf("保存配置失败: %w", err)
	}
	if oldAddr != addr {
		// 换了服务端，旧证书不再可信，清掉以便用新令牌重新注册
		for _, p := range []string{dup.Server.Cert, dup.Server.Key, dup.Server.CA} {
			_ = os.Remove(p)
		}
		a.addEvent("info", "服务端地址已变更，将使用令牌重新注册")
	}
	a.restart()
	return nil
}

// Reconnect 主动断开当前连接并立即重连。
func (a *Agent) Reconnect() {
	a.addEvent("info", "手动重连")
	a.restart()
}

func (a *Agent) restart() {
	a.mu.Lock()
	conn := a.conn
	a.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	select {
	case a.reload <- struct{}{}:
	default:
	}
}

// persistServer 注册成功后把服务端地址与名称写回内存配置与磁盘。
func (a *Agent) persistServer(addr, token, name string) {
	a.mu.Lock()
	a.cfg.Server.Addr = addr
	a.cfg.Server.EnrollToken = token
	a.cfg.Server.Name = name
	dup := *a.cfg
	a.mu.Unlock()
	if err := config.SaveUser(a.cfgPath, &dup); err != nil {
		a.log.Warn("保存配置失败", "err", err)
	}
}

func (a *Agent) snapshotCfg() *config.UserConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	dup := *a.cfg
	return &dup
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
