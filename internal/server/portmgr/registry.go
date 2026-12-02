// Package portmgr 负责代理端口的动态监听与热更新。
package portmgr

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Proxy 监听所需的代理信息。
type Proxy struct {
	ID          string
	ClientID    string
	Name        string
	Protocol    string
	BindAddr    string
	Port        int
	TargetAddr  string
	AppType     string // 绑定的应用类型（mysql/postgresql/...），空表示普通 TCP 转发
	AllowCIDRs  []string
	AllowNets   []*net.IPNet // AllowCIDRs 的预解析结果，避免每次连接重复解析
	MaxConns    int
	RateLimitMB int
	IdleTimeout time.Duration
}

// State 监听状态变更。
type State struct {
	ProxyID string
	State   string // listening / error / idle
	Msg     string
}

// Handler 处理一条到来的外部连接（实现方负责关闭连接）。
type Handler func(p Proxy, c net.Conn)

type entry struct {
	proxy atomic.Pointer[Proxy] // 配置可被 Sync 热更新，acceptLoop 需无锁读取
	ln    net.Listener
	conns int64
}

func (e *entry) current() Proxy {
	if p := e.proxy.Load(); p != nil {
		return *p
	}
	return Proxy{}
}

// Registry 管理所有代理端口监听器。
type Registry struct {
	mu      sync.Mutex
	entries map[string]*entry
	handler Handler
	onState func(State)

	// listen 是监听器工厂，默认 net.Listen；测试可注入慢速/失败实现。
	listen func(network, address string) (net.Listener, error)
}

// New 创建端口注册表。
func New(handler Handler, onState func(State)) *Registry {
	return &Registry{
		entries: map[string]*entry{},
		handler: handler,
		onState: onState,
		listen:  net.Listen,
	}
}

// Sync 将监听器对齐到期望配置，返回各代理的最终状态。
//
// 锁协议：r.mu 只保护快照与提交两段纯内存操作；阻塞的 net.Listen 与关闭旧
// 监听器都在锁外执行。并发 Sync 各自监听后在提交阶段去重：若同一 ID 已被
// 其它 Sync 登记，则关闭本次新建的多余监听器，因此同一 addr:port 最终只有
// 一个监听器。Remove/CloseAll 只争用 r.mu，慢速监听不会拖住它们。
func (r *Registry) Sync(list []Proxy) []State {
	// desired 以 ID 去重（后者覆盖前者），order 保留首次出现顺序以便稳定输出状态。
	desired := make(map[string]Proxy, len(list))
	order := make([]string, 0, len(list))
	for _, p := range list {
		if _, ok := desired[p.ID]; !ok {
			order = append(order, p.ID)
		}
		desired[p.ID] = p
	}

	var states []State
	var toClose []net.Listener
	var needListen []Proxy

	// 1) 快照：摘除不再需要或配置已变化的监听器，记录待关闭句柄。
	r.mu.Lock()
	for id, e := range r.entries {
		want, ok := desired[id]
		cur := e.current()
		if !ok || want.BindAddr != cur.BindAddr || want.Port != cur.Port || want.Protocol != cur.Protocol {
			toClose = append(toClose, e.ln)
			delete(r.entries, id)
			states = append(states, State{ProxyID: id, State: "idle"})
		}
	}
	// 2) 仍在监听且配置未变的代理只更新元数据；其余收集为待监听项。
	for _, id := range order {
		p := desired[id]
		if e, ok := r.entries[id]; ok {
			pc := p
			e.proxy.Store(&pc)
			continue
		}
		needListen = append(needListen, p)
	}
	r.mu.Unlock()

	// 3) 锁外关闭旧监听器（可能阻塞）。
	for _, ln := range toClose {
		_ = ln.Close()
	}

	// 4) 锁外执行可能阻塞的监听。
	type listenResult struct {
		proxy Proxy
		ln    net.Listener
		err   error
	}
	listen := r.listen
	if listen == nil {
		listen = net.Listen
	}
	results := make([]listenResult, 0, len(needListen))
	for _, p := range needListen {
		ln, err := listen("tcp", net.JoinHostPort(p.BindAddr, fmt.Sprintf("%d", p.Port)))
		results = append(results, listenResult{proxy: p, ln: ln, err: err})
	}
	resultByID := make(map[string]listenResult, len(results))
	for _, res := range results {
		resultByID[res.proxy.ID] = res
	}

	// 5) 提交：仅在锁内做内存变更，把成功创建的监听器登记进注册表。
	r.mu.Lock()
	var start []*entry
	var closeLater []net.Listener
	for _, id := range order {
		if _, ok := r.entries[id]; ok {
			// 防御性处理：若并发路径已登记监听器，丢弃本次新建的重复句柄。
			if res, ok := resultByID[id]; ok && res.ln != nil {
				closeLater = append(closeLater, res.ln)
			}
			states = append(states, State{ProxyID: id, State: "listening"})
			continue
		}
		res, ok := resultByID[id]
		if !ok {
			// 监听期间该代理已被并发 Remove/CloseAll 摘除，且本次无需新建监听。
			states = append(states, State{ProxyID: id, State: "idle"})
			continue
		}
		if res.ln != nil && res.err != nil {
			closeLater = append(closeLater, res.ln)
		}
		if res.err != nil {
			states = append(states, State{ProxyID: id, State: "error", Msg: fmt.Sprintf("端口监听失败: %v", res.err)})
			continue
		}
		e := &entry{ln: res.ln}
		pc := desired[id]
		e.proxy.Store(&pc)
		r.entries[id] = e
		states = append(states, State{ProxyID: id, State: "listening", Msg: ""})
		start = append(start, e)
	}
	r.mu.Unlock()

	// 6) 锁外关闭未提交的多余监听器，并启动 accept 循环（启动 goroutine 不阻塞）。
	for _, ln := range closeLater {
		_ = ln.Close()
	}
	for _, e := range start {
		go r.acceptLoop(e)
	}
	return states
}

// Remove 关闭并移除单个监听器。
func (r *Registry) Remove(proxyID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.entries[proxyID]; ok {
		_ = e.ln.Close()
		delete(r.entries, proxyID)
	}
}

// CloseAll 关闭全部监听器。
func (r *Registry) CloseAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, e := range r.entries {
		_ = e.ln.Close()
		delete(r.entries, id)
	}
}

// Count 返回当前监听器数量。
func (r *Registry) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Get 返回指定代理当前的运行配置，未在监听中则返回 false。
func (r *Registry) Get(proxyID string) (Proxy, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.entries[proxyID]; ok {
		return e.current(), true
	}
	return Proxy{}, false
}

// ActiveConns 返回某代理当前活跃连接数。
func (r *Registry) ActiveConns(proxyID string) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.entries[proxyID]; ok {
		return atomic.LoadInt64(&e.conns)
	}
	return 0
}

// ActiveSnapshot 返回全部代理的活跃连接数。
func (r *Registry) ActiveSnapshot() map[string]int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int64, len(r.entries))
	for id, e := range r.entries {
		out[id] = atomic.LoadInt64(&e.conns)
	}
	return out
}

// ListenerInfo 监听器运行状态（供运维检测）。
type ListenerInfo struct {
	ProxyID     string `json:"proxy_id"`
	ClientID    string `json:"client_id"`
	ProxyName   string `json:"proxy_name"`
	Protocol    string `json:"protocol"`
	BindAddr    string `json:"bind_addr"`
	Port        int    `json:"port"`
	TargetAddr  string `json:"target_addr"`
	ActiveConns int64  `json:"active_conns"`
}

// Details 返回当前所有监听器的详细信息，按端口升序。
func (r *Registry) Details() []ListenerInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]ListenerInfo, 0, len(r.entries))
	for id, e := range r.entries {
		p := e.current()
		out = append(out, ListenerInfo{
			ProxyID:     id,
			ClientID:    p.ClientID,
			ProxyName:   p.Name,
			Protocol:    p.Protocol,
			BindAddr:    p.BindAddr,
			Port:        p.Port,
			TargetAddr:  p.TargetAddr,
			ActiveConns: atomic.LoadInt64(&e.conns),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

func (r *Registry) acceptLoop(e *entry) {
	var backoff time.Duration
	for {
		c, err := e.ln.Accept()
		if err != nil {
			// 监听器已关闭（CloseAll / Remove / 配置热更新）时静默退出。
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// 其它错误（如文件描述符瞬时耗尽）退避重试，避免监听器被静默放弃。
			if backoff == 0 {
				backoff = 5 * time.Millisecond
			} else {
				backoff *= 2
			}
			if backoff > time.Second {
				backoff = time.Second
			}
			time.Sleep(backoff)
			continue
		}
		backoff = 0
		p := e.current()
		atomic.AddInt64(&e.conns, 1)
		go func() {
			defer atomic.AddInt64(&e.conns, -1)
			defer c.Close()
			r.handler(p, c)
		}()
	}
}
