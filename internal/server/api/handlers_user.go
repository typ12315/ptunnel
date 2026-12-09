package api

import (
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"ptunnel/internal/tunnel"
)

// userConn 把用户端隧道流包装成一条「来源为用户端真实出口地址」的连接。
// proxy.PortHandler 通过 RemoteAddr 做白名单判定与审计，通过 UserIdent 标注用户身份。
type userConn struct {
	net.Conn
	clientID   string
	clientName string
	proxyID    string
	remote     net.Addr
	revoked    atomic.Bool
}

func (c *userConn) RemoteAddr() net.Addr { return c.remote }

// UserLabel 实现 proxy.UserIdent。
func (c *userConn) UserLabel() (string, string) { return c.clientID, c.clientName }

// CloseReason 实现 proxy.CloseReasoner：因撤销授权被关闭时标注为 user_revoked。
func (c *userConn) CloseReason() string {
	if c.revoked.Load() {
		return "user_revoked"
	}
	return ""
}

// closeRevoked 标记为用户授权被撤销后关闭，供审计记录结束原因。
func (c *userConn) closeRevoked() {
	c.revoked.Store(true)
	_ = c.Close()
}

// staticAddr 仅用于承载 "ip:port" 文本形式的远端地址。
type staticAddr string

func (a staticAddr) Network() string { return "tcp" }
func (a staticAddr) String() string  { return string(a) }

// HandleUserStream 处理用户端主动打开的数据流：校验授权后交给现有转发逻辑。
// 由 clientmgr 在会话层注入调用。
func (s *Server) HandleUserStream(clientID, remoteAddr string, stream net.Conn) {
	defer stream.Close()

	// 流头必须在短时间内到达，避免半开连接长期占用配额
	_ = stream.SetReadDeadline(time.Now().Add(10 * time.Second))
	proxyID, _, err := tunnel.ReadStreamHeader(stream)
	if err != nil {
		return
	}
	_ = stream.SetReadDeadline(time.Time{})

	ok, err := s.st.HasGrant(clientID, proxyID)
	if err != nil {
		s.log.Warn("查询用户端授权失败", "client", clientID, "proxy", proxyID, "remote", remoteAddr, "err", err)
		return
	}
	if !ok {
		s.log.Warn("用户端请求未授权的代理", "client", clientID, "proxy", proxyID, "remote", remoteAddr)
		return
	}
	p, running := s.ports.Get(proxyID)
	if !running {
		s.log.Warn("用户端请求的代理未在监听", "client", clientID, "proxy", proxyID)
		return
	}
	cl, err := s.st.GetClient(clientID)
	if err != nil {
		s.log.Warn("查询用户端信息失败", "client", clientID, "err", err)
		return
	}
	if cl == nil {
		return
	}

	uc := &userConn{
		Conn:       stream,
		clientID:   clientID,
		clientName: cl.Name,
		proxyID:    proxyID,
		remote:     staticAddr(remoteAddr),
	}
	s.trackUserConn(uc)
	defer s.untrackUserConn(uc)

	s.ph.PortHandler(p, uc)
}

func (s *Server) trackUserConn(c *userConn) {
	s.userMu.Lock()
	s.userConns[c] = struct{}{}
	s.userMu.Unlock()
}

func (s *Server) untrackUserConn(c *userConn) {
	s.userMu.Lock()
	delete(s.userConns, c)
	s.userMu.Unlock()
}

// closeUserConns 关闭指定用户端对指定代理的活动连接；proxyIDs 为空表示该用户端的全部连接。
func (s *Server) closeUserConns(clientID string, proxyIDs map[string]bool) int {
	s.userMu.Lock()
	targets := make([]*userConn, 0)
	for c := range s.userConns {
		if c.clientID != clientID {
			continue
		}
		if proxyIDs != nil && !proxyIDs[c.proxyID] {
			continue
		}
		targets = append(targets, c)
	}
	s.userMu.Unlock()
	for _, c := range targets {
		c.closeRevoked()
	}
	return len(targets)
}

// handleGetProxyGrants 返回某代理已授权的用户端列表。
func (s *Server) handleGetProxyGrants(c *gin.Context) {
	id := c.Param("id")
	if _, ok := s.loadAccessibleProxy(c, id); !ok {
		return
	}
	ids, err := s.st.ListGrantProxyIDs(id)
	if err != nil {
		s.failInternal(c, err, "查询授权失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"client_ids": ids})
}

type setGrantsReq struct {
	ClientIDs []string `json:"client_ids"`
}

// handlePutProxyGrants 全量替换某代理的授权用户端。
func (s *Server) handlePutProxyGrants(c *gin.Context) {
	id := c.Param("id")
	if _, ok := s.loadAccessibleProxy(c, id); !ok {
		return
	}
	var req setGrantsReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请求体格式错误")
		return
	}
	seen := map[string]bool{}
	cleaned := make([]string, 0, len(req.ClientIDs))
	for _, cid := range req.ClientIDs {
		if cid == "" || seen[cid] {
			continue
		}
		cl, err := s.st.GetClient(cid)
		if err != nil {
			s.failInternal(c, err, "查询用户端失败")
			return
		}
		if cl == nil || cl.Kind != "user" {
			fail(c, http.StatusBadRequest, "invalid_client", "只能授权给用户端（kind=user）")
			return
		}
		seen[cid] = true
		cleaned = append(cleaned, cid)
	}

	before, err := s.st.ListGrantProxyIDs(id)
	if err != nil {
		s.failInternal(c, err, "查询授权失败")
		return
	}
	if err := s.st.SetGrants(id, cleaned); err != nil {
		s.failInternal(c, err, "保存授权失败")
		return
	}

	// 被撤销的用户端：立即断开其对该代理的活动连接
	removed := map[string]bool{}
	for _, cid := range before {
		if !seen[cid] {
			removed[cid] = true
		}
	}
	for cid := range removed {
		s.closeUserConns(cid, map[string]bool{id: true})
	}
	// 受影响的用户端（新增 + 移除）都重新下发授权
	for _, cid := range before {
		if err := s.mgr.PushUserGrants(cid); err != nil {
			s.logWarn(c, "下发用户端授权失败", err, "op", "push_user_grants", "client", cid)
		}
	}
	for _, cid := range cleaned {
		if !containsStr(before, cid) {
			if err := s.mgr.PushUserGrants(cid); err != nil {
				s.logWarn(c, "下发用户端授权失败", err, "op", "push_user_grants", "client", cid)
			}
		}
	}

	s.audit(c, "proxy.grant", "proxy", id, "更新授权用户端，共 "+strconv.Itoa(len(cleaned))+" 个")
	c.JSON(http.StatusOK, gin.H{"ok": true, "client_ids": cleaned})
}

// handleGetClientGrants 返回某用户端被授权的代理列表（管理界面用，包含已停用/未审批的代理）。
// 普通用户只返回自己可见代理的授权，避免泄露其他用户的代理信息。
func (s *Server) handleGetClientGrants(c *gin.Context) {
	id := c.Param("id")
	if _, ok := s.loadAccessibleClient(c, id); !ok {
		return
	}
	list, err := s.st.ListGrantsByClientAll(id)
	if err != nil {
		s.failInternal(c, err, "查询授权失败")
		return
	}
	if u := currentUser(c); u != nil && u.Role != "admin" {
		ids, err := s.st.ListVisibleProxyIDs(u.ID)
		if err != nil {
			s.failInternal(c, err, "查询代理可见范围失败")
			return
		}
		visible := make(map[string]bool, len(ids))
		for _, pid := range ids {
			visible[pid] = true
		}
		filtered := list[:0]
		for _, g := range list {
			if visible[g.ProxyID] {
				filtered = append(filtered, g)
			}
		}
		list = filtered
	}
	c.JSON(http.StatusOK, gin.H{"items": list})
}

type clientGrantReq struct {
	ProxyID string `json:"proxy_id" binding:"required"`
}

// handleAddClientGrant 为某用户端新增一条代理授权。
func (s *Server) handleAddClientGrant(c *gin.Context) {
	cl, ok := s.loadAccessibleClient(c, c.Param("id"))
	if !ok {
		return
	}
	if cl.Kind != "user" {
		fail(c, http.StatusBadRequest, "invalid_client", "只有用户端可以分配代理权限")
		return
	}
	var req clientGrantReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请选择要授权的代理")
		return
	}
	p, ok := s.loadAccessibleProxy(c, req.ProxyID)
	if !ok {
		return
	}
	if err := s.st.AddGrant(p.ID, cl.ID); err != nil {
		s.failInternal(c, err, "保存授权失败")
		return
	}
	if err := s.mgr.PushUserGrants(cl.ID); err != nil {
		s.logWarn(c, "下发用户端授权失败", err, "op", "push_user_grants", "client", cl.ID)
	}
	s.audit(c, "proxy.grant", "proxy", p.ID, "为用户端 "+cl.Name+" 新增授权")
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleDeleteClientGrant 删除某用户端的一条代理授权，并断开该用户端对该代理的活动连接。
func (s *Server) handleDeleteClientGrant(c *gin.Context) {
	cl, ok := s.loadAccessibleClient(c, c.Param("id"))
	if !ok {
		return
	}
	if cl.Kind != "user" {
		fail(c, http.StatusBadRequest, "invalid_client", "只有用户端可以分配代理权限")
		return
	}
	p, ok := s.loadAccessibleProxy(c, c.Param("proxy_id"))
	if !ok {
		return
	}
	if err := s.st.DeleteGrant(p.ID, cl.ID); err != nil {
		s.failInternal(c, err, "删除授权失败")
		return
	}
	s.closeUserConns(cl.ID, map[string]bool{p.ID: true})
	if err := s.mgr.PushUserGrants(cl.ID); err != nil {
		s.logWarn(c, "下发用户端授权失败", err, "op", "push_user_grants", "client", cl.ID)
	}
	s.audit(c, "proxy.revoke", "proxy", p.ID, "撤销用户端 "+cl.Name+" 的授权")
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
