package portmgr

import (
	"net"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"
)

// allocPorts 一次性占用 n 个回环端口后释放，保证返回的端口互不重复。
func allocPorts(t *testing.T, n int) []int {
	t.Helper()
	lns := make([]net.Listener, 0, n)
	ports := make([]int, 0, n)
	for i := 0; i < n; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			for _, l := range lns {
				_ = l.Close()
			}
			t.Fatalf("分配测试端口失败: %v", err)
		}
		lns = append(lns, ln)
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	for _, l := range lns {
		_ = l.Close()
	}
	return ports
}

func findState(states []State, id string) (State, bool) {
	for _, s := range states {
		if s.ProxyID == id {
			return s, true
		}
	}
	return State{}, false
}

func proxyFor(id string, port int) Proxy {
	return Proxy{ID: id, BindAddr: "127.0.0.1", Port: port, Protocol: "tcp"}
}

// TestSyncReturnsStatePerProxy 校验返回值语义：每个输入代理各有一个最终状态，
// 被移除或改绑的旧监听器额外返回一个 idle 状态。
func TestSyncReturnsStatePerProxy(t *testing.T) {
	ports := allocPorts(t, 2)
	reg := New(func(Proxy, net.Conn) {}, nil)
	defer reg.CloseAll()

	specs := []Proxy{proxyFor("a", ports[0]), proxyFor("b", ports[1])}

	states := reg.Sync(specs)
	if len(states) != 2 {
		t.Fatalf("首次 Sync 期望 2 个状态，实际 %d: %+v", len(states), states)
	}
	for _, id := range []string{"a", "b"} {
		st, ok := findState(states, id)
		if !ok || st.State != "listening" {
			t.Fatalf("%s 期望 listening，实际 %+v (存在=%v)", id, st, ok)
		}
	}

	// 配置未变时仍应返回每个代理的 listening 状态。
	states = reg.Sync(specs)
	if len(states) != 2 {
		t.Fatalf("重复 Sync 期望 2 个状态，实际 %d: %+v", len(states), states)
	}
	for _, id := range []string{"a", "b"} {
		st, _ := findState(states, id)
		if st.State != "listening" {
			t.Fatalf("%s 期望 listening，实际 %q", id, st.State)
		}
	}

	// 移除 b：a 仍 listening，b 返回 idle。
	states = reg.Sync([]Proxy{proxyFor("a", ports[0])})
	if len(states) != 2 {
		t.Fatalf("移除 b 后期望 2 个状态（a listening + b idle），实际 %d: %+v", len(states), states)
	}
	if st, _ := findState(states, "a"); st.State != "listening" {
		t.Fatalf("a 期望 listening，实际 %q", st.State)
	}
	if st, _ := findState(states, "b"); st.State != "idle" {
		t.Fatalf("b 期望 idle，实际 %q", st.State)
	}
	if reg.Count() != 1 {
		t.Fatalf("移除后期望 1 个监听器，实际 %d", reg.Count())
	}
}

// TestSyncPortConflict 先占用端口，再让 Sync 绑定同一端口，必须返回 error 状态。
func TestSyncPortConflict(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占用测试端口失败: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	reg := New(func(Proxy, net.Conn) {}, nil)
	defer reg.CloseAll()

	states := reg.Sync([]Proxy{proxyFor("conflict", port)})
	st, ok := findState(states, "conflict")
	if !ok {
		t.Fatalf("缺少代理状态: %+v", states)
	}
	if st.State != "error" {
		t.Fatalf("端口冲突期望 error，实际 %q (%s)", st.State, st.Msg)
	}
	if st.Msg == "" {
		t.Fatal("error 状态应包含失败原因")
	}
	if reg.Count() != 0 {
		t.Fatalf("冲突端口不应登记监听器，实际 Count=%d", reg.Count())
	}
}

// TestSyncBlockedListenDoesNotBlockRemoveOrCloseAll 证明一个慢速监听不会阻塞
// 其它代理的 Remove / CloseAll。
func TestSyncBlockedListenDoesNotBlockRemoveOrCloseAll(t *testing.T) {
	cases := []struct {
		name string
		op   func(*Registry)
	}{
		{"Remove", func(r *Registry) { r.Remove("a") }},
		{"CloseAll", func(r *Registry) { r.CloseAll() }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ports := allocPorts(t, 2)
			aPort, bPort := ports[0], ports[1]

			realListen := net.Listen
			entered := make(chan struct{})
			release := make(chan struct{})
			var enteredOnce, releaseOnce sync.Once
			releaseFn := func() { releaseOnce.Do(func() { close(release) }) }

			reg := New(func(Proxy, net.Conn) {}, nil)
			blockAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(bPort))
			reg.listen = func(network, address string) (net.Listener, error) {
				if address == blockAddr {
					enteredOnce.Do(func() { close(entered) })
					<-release
				}
				return realListen(network, address)
			}
			defer reg.CloseAll()
			defer releaseFn()

			// 先让 a 正常监听。
			reg.Sync([]Proxy{proxyFor("a", aPort)})
			if _, ok := reg.Get("a"); !ok {
				t.Fatal("a 未建立监听")
			}

			// 第二次 Sync 在 b 的监听上阻塞。
			syncDone := make(chan struct{})
			go func() {
				reg.Sync([]Proxy{proxyFor("a", aPort), proxyFor("b", bPort)})
				close(syncDone)
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("未进入预期的慢速监听")
			}

			// 慢速监听阻塞期间，对其它代理的操作必须及时返回。
			opDone := make(chan struct{})
			go func() {
				tc.op(reg)
				close(opDone)
			}()
			select {
			case <-opDone:
			case <-time.After(3 * time.Second):
				t.Fatalf("慢速监听阻塞了 %s", tc.name)
			}

			releaseFn()
			select {
			case <-syncDone:
			case <-time.After(3 * time.Second):
				t.Fatal("放行后 Sync 仍未完成")
			}

			if tc.name == "Remove" {
				if _, ok := reg.Get("a"); ok {
					t.Fatal("Remove 后 a 仍在监听")
				}
			}
		})
	}
}

// TestSyncConcurrentRemoveCloseAll 在 -race 下并发执行 Sync / Remove / CloseAll，
// 要求无数据竞争、无死锁、无监听器泄漏。
func TestSyncConcurrentRemoveCloseAll(t *testing.T) {
	base := runtime.NumGoroutine()
	ports := allocPorts(t, 5)
	reg := New(func(_ Proxy, c net.Conn) { _ = c.Close() }, nil)

	mk := func(idx ...int) []Proxy {
		out := make([]Proxy, 0, len(idx))
		for _, i := range idx {
			out = append(out, proxyFor("p"+strconv.Itoa(i), ports[i]))
		}
		return out
	}
	all := mk(0, 1, 2, 3, 4)

	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 120; i++ {
				var sub []Proxy
				switch i % 4 {
				case 0:
					sub = all
				case 1:
					sub = mk(0, 1, 2)
				case 2:
					sub = mk(1, 2, 3, 4)
				case 3:
					sub = mk(2, 4)
				}
				reg.Sync(sub)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 120; i++ {
			reg.Remove("p" + strconv.Itoa(i%5))
			time.Sleep(time.Millisecond)
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			reg.CloseAll()
			time.Sleep(2 * time.Millisecond)
		}
	}()

	wg.Wait()
	reg.CloseAll()

	if reg.Count() != 0 {
		t.Fatalf("最终 CloseAll 后仍有 %d 个监听器", reg.Count())
	}
	waitGoroutinesBack(t, base+2, 5*time.Second)
}

// TestCloseAllStopsAcceptLoops 校验 CloseAll 后 accept 循环全部退出，不泄漏 goroutine。
func TestCloseAllStopsAcceptLoops(t *testing.T) {
	base := runtime.NumGoroutine()
	ports := allocPorts(t, 4)
	reg := New(func(_ Proxy, c net.Conn) { _ = c.Close() }, nil)

	specs := make([]Proxy, 0, len(ports))
	for i, p := range ports {
		specs = append(specs, proxyFor("g"+strconv.Itoa(i), p))
	}
	reg.Sync(specs)
	if reg.Count() != len(specs) {
		t.Fatalf("期望 %d 个监听器，实际 %d", len(specs), reg.Count())
	}

	reg.CloseAll()
	if reg.Count() != 0 {
		t.Fatalf("CloseAll 后监听器数量应为 0，实际 %d", reg.Count())
	}
	waitGoroutinesBack(t, base+2, 5*time.Second)
}

// waitGoroutinesBack 轮询直到 goroutine 数回落到上限以内。
func waitGoroutinesBack(t *testing.T, limit int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		cur := runtime.NumGoroutine()
		if cur <= limit {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutine 未回落：当前 %d，上限 %d", cur, limit)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
