package api

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"ptunnel/internal/store"
)

// newScopeTestServer 构造仅含存储依赖的 Server，用于校验访问控制辅助函数。
func newScopeTestServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(store.Options{SQLitePath: filepath.Join(t.TempDir(), "scope.db")})
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &Server{st: st}
}

func seedClient(t *testing.T, st *store.Store, id, name, kind string, owner int64) {
	t.Helper()
	if err := st.CreateClient(&store.Client{ID: id, Name: name, Kind: kind, OwnerID: owner, Enabled: true, Status: "offline"}); err != nil {
		t.Fatalf("创建客户端失败: %v", err)
	}
}

// TestCanAccessClient 普通用户不能访问他人的内网客户端，但可访问全部用户端。
func TestCanAccessClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := newScopeTestServer(t)
	seedClient(t, s.st, "own", "own-agent", "agent", 1)
	seedClient(t, s.st, "other", "other-agent", "agent", 2)
	seedClient(t, s.st, "uc", "user-client", "user", 2)

	cases := []struct {
		name string
		user *store.User
		id   string
		want bool
	}{
		{"管理员可访问任意客户端", &store.User{ID: 2, Role: "admin"}, "own", true},
		{"普通用户可访问自己创建的客户端", &store.User{ID: 1, Role: "user"}, "own", true},
		{"普通用户不能访问他人的内网客户端", &store.User{ID: 1, Role: "user"}, "other", false},
		{"普通用户可访问全部用户端", &store.User{ID: 1, Role: "user"}, "uc", true},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("user", tc.user)
		got, err := s.canAccessClient(c, tc.id)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestCanAccessClientAfterGrant 授权后普通用户可完整访问被授权的内网客户端。
func TestCanAccessClientAfterGrant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := newScopeTestServer(t)
	seedClient(t, s.st, "other", "other-agent", "agent", 2)
	if err := s.st.SetUserClientAccess(1, []string{"other"}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("user", &store.User{ID: 1, Role: "user"})
	ok, err := s.canAccessClient(c, "other")
	if err != nil || !ok {
		t.Fatalf("授权后应可访问: ok=%v err=%v", ok, err)
	}
}