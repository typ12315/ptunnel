package userconsole

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGuardToken(t *testing.T) {
	srv := &Server{token: "secret"}
	called := false
	handler := srv.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))

	do := func(method, target string, headers map[string]string) *httptest.ResponseRecorder {
		called = false
		req := httptest.NewRequest(method, target, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	t.Run("缺少令牌", func(t *testing.T) {
		rec := do(http.MethodGet, "http://127.0.0.1/api/status", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("状态码=%d, 期望 401", rec.Code)
		}
		if called {
			t.Fatal("未授权请求不应进入业务处理")
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["message"] != "控制台令牌无效" {
			t.Fatalf("提示=%q", body["message"])
		}
	})

	t.Run("错误令牌", func(t *testing.T) {
		rec := do(http.MethodGet, "http://127.0.0.1/api/status", map[string]string{"X-Console-Token": "bad"})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("状态码=%d, 期望 401", rec.Code)
		}
	})

	t.Run("请求头令牌", func(t *testing.T) {
		rec := do(http.MethodGet, "http://127.0.0.1/api/status", map[string]string{"X-Console-Token": "secret"})
		if rec.Code != http.StatusOK || !called {
			t.Fatalf("状态码=%d called=%v", rec.Code, called)
		}
	})

	t.Run("查询参数令牌", func(t *testing.T) {
		rec := do(http.MethodGet, "http://127.0.0.1/api/events?token=secret", nil)
		if rec.Code != http.StatusOK || !called {
			t.Fatalf("状态码=%d called=%v", rec.Code, called)
		}
	})

	t.Run("首页无需令牌", func(t *testing.T) {
		rec := do(http.MethodGet, "http://127.0.0.1/", nil)
		if rec.Code != http.StatusOK || !called {
			t.Fatalf("状态码=%d called=%v", rec.Code, called)
		}
	})

	t.Run("非法 Host", func(t *testing.T) {
		rec := do(http.MethodGet, "http://evil.example/api/status", nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("状态码=%d, 期望 403", rec.Code)
		}
	})

	t.Run("POST 缺少 JSON Content-Type", func(t *testing.T) {
		rec := do(http.MethodPost, "http://127.0.0.1/api/reconnect", map[string]string{"X-Console-Token": "secret"})
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("状态码=%d, 期望 415", rec.Code)
		}
	})

	t.Run("POST 缺少令牌", func(t *testing.T) {
		rec := do(http.MethodPost, "http://127.0.0.1/api/reconnect", map[string]string{"Content-Type": "application/json"})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("状态码=%d, 期望 401", rec.Code)
		}
	})
}

func TestTokenEqualRejectsEmpty(t *testing.T) {
	if tokenEqual("", "") {
		t.Fatal("空令牌不应视为匹配")
	}
	if tokenEqual("abc", "") {
		t.Fatal("空请求令牌不应匹配")
	}
	if !tokenEqual("abc", "abc") {
		t.Fatal("相同令牌应匹配")
	}
}
