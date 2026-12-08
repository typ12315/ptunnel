package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"ptunnel/internal/store"
)

// canAccessClient 判断当前用户是否可访问指定客户端。
// admin 全部可见；用户端（kind=user）对所有登录用户开放；内网客户端仅限自己创建或被授权。
func (s *Server) canAccessClient(c *gin.Context, clientID string) (bool, error) {
	u := currentUser(c)
	if u == nil {
		return false, nil
	}
	if u.Role == "admin" {
		return true, nil
	}
	return s.st.CanAccessClient(u.ID, clientID)
}

// loadAccessibleClient 读取客户端并校验访问权限。
// 无权限时统一按「不存在」返回，避免普通用户探测其他用户的数据。
func (s *Server) loadAccessibleClient(c *gin.Context, id string) (*store.Client, bool) {
	cl, err := s.st.GetClient(id)
	if err != nil {
		s.failInternal(c, err, "查询客户端失败")
		return nil, false
	}
	if cl == nil {
		fail(c, http.StatusNotFound, "not_found", "客户端不存在")
		return nil, false
	}
	ok, err := s.canAccessClient(c, id)
	if err != nil {
		s.failInternal(c, err, "校验客户端权限失败")
		return nil, false
	}
	if !ok {
		fail(c, http.StatusNotFound, "not_found", "客户端不存在")
		return nil, false
	}
	return cl, true
}

// loadAccessibleProxy 读取代理并校验所属客户端的访问权限。
func (s *Server) loadAccessibleProxy(c *gin.Context, id string) (*store.Proxy, bool) {
	p, err := s.st.GetProxy(id)
	if err != nil {
		s.failInternal(c, err, "查询代理失败")
		return nil, false
	}
	if p == nil {
		fail(c, http.StatusNotFound, "not_found", "代理不存在")
		return nil, false
	}
	ok, err := s.canAccessClient(c, p.ClientID)
	if err != nil {
		s.failInternal(c, err, "校验代理权限失败")
		return nil, false
	}
	if !ok {
		fail(c, http.StatusNotFound, "not_found", "代理不存在")
		return nil, false
	}
	return p, true
}