package store

import "testing"

func mustClient(t *testing.T, st *Store, id, name, kind string, owner int64) {
	t.Helper()
	if err := st.CreateClient(&Client{ID: id, Name: name, Kind: kind, OwnerID: owner, Enabled: true, Status: "offline"}); err != nil {
		t.Fatalf("创建客户端 %s 失败: %v", name, err)
	}
}

func mustProxy(t *testing.T, st *Store, id, clientID string, port int) {
	t.Helper()
	if err := st.CreateProxy(&Proxy{ID: id, ClientID: clientID, Name: id, Protocol: "tcp",
		BindAddr: "0.0.0.0", RemotePort: port, TargetAddr: "127.0.0.1:80", Enabled: true,
		Approval: "approved", Origin: "server", State: "idle"}); err != nil {
		t.Fatalf("创建代理 %s 失败: %v", id, err)
	}
}

// TestClientVisibility 校验普通用户可见范围：自己创建的、被授权的内网客户端，以及全部用户端。
func TestClientVisibility(t *testing.T) {
	st := newTestStore(t)
	const u1, u2 = int64(1), int64(2)
	mustClient(t, st, "c1", "own-agent", "agent", u1)
	mustClient(t, st, "c2", "other-agent", "agent", u2)
	mustClient(t, st, "c3", "admin-agent", "agent", 0)
	mustClient(t, st, "u2c", "user-client", "user", u2)

	list, err := st.ListClientsVisible(u1, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("可见客户端数量异常: %d", len(list))
	}
	seen := map[string]bool{}
	for _, c := range list {
		seen[c.ID] = true
	}
	if !seen["c1"] || !seen["u2c"] {
		t.Fatalf("应可见自己创建的内网客户端与全部用户端: %+v", seen)
	}
	if seen["c2"] || seen["c3"] {
		t.Fatalf("不应可见未授权的内网客户端: %+v", seen)
	}

	// 授权后可见 c2
	if err := st.SetUserClientAccess(u1, []string{"c2"}); err != nil {
		t.Fatal(err)
	}
	list, _ = st.ListClientsVisible(u1, "agent")
	if len(list) != 2 {
		t.Fatalf("授权后应可见 2 个内网客户端: %d", len(list))
	}

	for _, tc := range []struct {
		id   string
		want bool
	}{{"c1", true}, {"c2", true}, {"c3", false}, {"u2c", true}, {"missing", false}} {
		ok, err := st.CanAccessClient(u1, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if ok != tc.want {
			t.Fatalf("CanAccessClient(%s)=%v, want %v", tc.id, ok, tc.want)
		}
	}

	// 授权列表可被整体替换
	if err := st.SetUserClientAccess(u1, []string{}); err != nil {
		t.Fatal(err)
	}
	ids, err := st.ListUserClientAccess(u1)
	if err != nil || len(ids) != 0 {
		t.Fatalf("授权清空失败: %v %+v", err, ids)
	}
	if ok, _ := st.CanAccessClient(u1, "c2"); ok {
		t.Fatal("撤销授权后不应再可访问 c2")
	}
}

// TestProxyVisibility 代理可见范围跟随所属客户端。
func TestProxyVisibility(t *testing.T) {
	st := newTestStore(t)
	const u1, u2 = int64(1), int64(2)
	mustClient(t, st, "c1", "own-agent", "agent", u1)
	mustClient(t, st, "c2", "other-agent", "agent", u2)
	mustProxy(t, st, "p1", "c1", 20001)
	mustProxy(t, st, "p2", "c2", 20002)

	list, err := st.ListProxiesVisible(u1, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "p1" {
		t.Fatalf("普通用户应只看到自己客户端的代理: %+v", list)
	}
	all, err := st.ListProxies("")
	if err != nil || len(all) != 2 {
		t.Fatalf("管理员直连查询异常: %v %d", err, len(all))
	}
}

// TestDeleteClientCleansAccess 删除客户端时清理授权记录。
func TestDeleteClientCleansAccess(t *testing.T) {
	st := newTestStore(t)
	mustClient(t, st, "c1", "own-agent", "agent", 1)
	if err := st.SetUserClientAccess(2, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteClient("c1"); err != nil {
		t.Fatal(err)
	}
	ids, err := st.ListUserClientAccess(2)
	if err != nil || len(ids) != 0 {
		t.Fatalf("删除客户端后授权应被清理: %v %+v", err, ids)
	}
}

// TestGrantAddDelete 校验按用户端维度新增/删除代理授权及其幂等性。
func TestGrantAddDelete(t *testing.T) {
	st := newTestStore(t)
	mustClient(t, st, "agent1", "agent", "agent", 1)
	mustClient(t, st, "user1", "user", "user", 1)
	mustProxy(t, st, "p1", "agent1", 20001)

	// 幂等新增：重复调用只保留一条
	if err := st.AddGrant("p1", "user1"); err != nil {
		t.Fatal(err)
	}
	if err := st.AddGrant("p1", "user1"); err != nil {
		t.Fatal(err)
	}
	all, err := st.ListGrantsByClientAll("user1")
	if err != nil || len(all) != 1 || all[0].ProxyID != "p1" || all[0].RemotePort != 20001 {
		t.Fatalf("授权列表异常: %v %+v", err, all)
	}
	active, err := st.ListGrantsByClient("user1")
	if err != nil || len(active) != 1 {
		t.Fatalf("生效授权列表异常: %v %+v", err, active)
	}

	// 代理停用后：管理列表仍可见，生效列表不再下发
	if err := st.SetProxyEnabled("p1", false); err != nil {
		t.Fatal(err)
	}
	all, _ = st.ListGrantsByClientAll("user1")
	if len(all) != 1 {
		t.Fatalf("管理列表应保留停用代理的授权: %d", len(all))
	}
	active, _ = st.ListGrantsByClient("user1")
	if len(active) != 0 {
		t.Fatalf("停用代理不应出现在生效授权中: %d", len(active))
	}

	// 删除授权
	if err := st.DeleteGrant("p1", "user1"); err != nil {
		t.Fatal(err)
	}
	all, _ = st.ListGrantsByClientAll("user1")
	if len(all) != 0 {
		t.Fatalf("删除后授权列表应为空: %d", len(all))
	}
}