package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"ptunnel/internal/auth"
	"ptunnel/internal/release"
	"ptunnel/internal/server/clientmgr"
	"ptunnel/internal/store"
)

type clientDTO struct {
	*store.Client
	Online        bool                    `json:"online"`
	ProxyCount    int                     `json:"proxy_count"`
	PendingCount  int                     `json:"pending_count"`
	LatestVersion string                  `json:"latest_version"`
	Upgradable    bool                    `json:"upgradable"`
	Upgrade       *clientmgr.UpgradeState `json:"upgrade,omitempty"`
	GrantCount    int                     `json:"grant_count"`
}

func (s *Server) toClientDTO(gc *gin.Context, c *store.Client) clientDTO {
	idx, err := s.rel.Index(c.Kind)
	if err != nil {
		s.logWarn(gc, "读取升级包索引失败", err, "op", "release_index")
	}
	return s.toClientDTOWith(gc, c, idx)
}

// toClientDTOWith 使用预取的版本索引构造 DTO，避免列表接口逐行查询升级包。
func (s *Server) toClientDTOWith(gc *gin.Context, c *store.Client, idx map[string]string) clientDTO {
	proxies, err := s.st.ListProxies(c.ID)
	if err != nil {
		s.logWarn(gc, "查询客户端代理失败", err, "op", "list_proxies", "client", c.ID)
	}
	pending := 0
	for _, p := range proxies {
		if p.Approval == "pending" {
			pending++
		}
	}
	latest := idx[c.OS+"/"+c.Arch]
	grants := 0
	if c.Kind == "user" {
		if g, err := s.st.ListGrantsByClient(c.ID); err == nil {
			grants = len(g)
		} else {
			s.logWarn(gc, "查询客户端授权失败", err, "op", "list_grants", "client", c.ID)
		}
	}
	return clientDTO{
		Client:        c,
		Online:        s.mgr.IsOnline(c.ID),
		ProxyCount:    len(proxies),
		PendingCount:  pending,
		LatestVersion: latest,
		Upgradable:    release.IsUpgradeable(c.Version, latest),
		Upgrade:       s.mgr.UpgradeStateFor(c.ID),
		GrantCount:    grants,
	}
}

func (s *Server) handleListClients(c *gin.Context) {
	list, err := s.st.ListClientsByKind(strings.ToLower(strings.TrimSpace(c.Query("kind"))))
	if err != nil {
		s.failInternal(c, err, "查询客户端失败")
		return
	}
	out := make([]clientDTO, 0, len(list))
	idxAgent, err := s.rel.Index(store.ReleaseKindAgent)
	if err != nil {
		s.logWarn(c, "读取升级包索引失败", err, "op", "release_index")
	}
	idxUser, err := s.rel.Index(store.ReleaseKindUser)
	if err != nil {
		s.logWarn(c, "读取升级包索引失败", err, "op", "release_index")
	}
	for _, cl := range list {
		idx := idxAgent
		if cl.Kind == store.ReleaseKindUser {
			idx = idxUser
		}
		out = append(out, s.toClientDTOWith(c, cl, idx))
	}
	c.JSON(http.StatusOK, gin.H{"items": out, "total": len(out)})
}

type createClientReq struct {
	Name   string `json:"name" binding:"required"`
	Remark string `json:"remark"`
	// Kind 客户端类型：agent（默认，提供代理）/ user（用户端，消费代理）
	Kind string `json:"kind"`
}

func (s *Server) handleCreateClient(c *gin.Context) {
	var req createClientReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请填写客户端名称")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = "agent"
	}
	if kind != "agent" && kind != "user" {
		fail(c, http.StatusBadRequest, "invalid_kind", "类型仅支持 agent（内网客户端）或 user（用户端）")
		return
	}
	existing, err := s.st.GetClientByName(req.Name)
	if err != nil {
		s.failInternal(c, err, "查询客户端失败")
		return
	}
	if existing != nil {
		fail(c, http.StatusConflict, "name_exists", "客户端名称已存在")
		return
	}
	token := auth.RandomToken()
	cl := &store.Client{
		ID:        uuid.NewString(),
		Name:      req.Name,
		Remark:    req.Remark,
		Enabled:   true,
		Status:    "offline",
		Kind:      kind,
		TokenHash: auth.TokenHash(token),
	}
	expire := time.Now().Add(15 * time.Minute)
	cl.TokenExpire = &expire
	if err := s.st.CreateClient(cl); err != nil {
		s.failInternal(c, err, "创建客户端失败")
		return
	}
	s.audit(c, "client.create", "client", cl.ID, "新建客户端: "+cl.Name)
	c.JSON(http.StatusOK, gin.H{
		"client":       s.toClientDTO(c, cl),
		"enroll_token": token,
		"token_expire": expire,
	})
}

func (s *Server) handleGetClient(c *gin.Context) {
	cl, err := s.st.GetClient(c.Param("id"))
	if err != nil {
		s.failInternal(c, err, "查询客户端失败")
		return
	}
	if cl == nil {
		fail(c, http.StatusNotFound, "not_found", "客户端不存在")
		return
	}
	proxies, err := s.st.ListProxies(cl.ID)
	if err != nil {
		s.logWarn(c, "查询客户端代理失败", err, "op", "list_proxies", "client", cl.ID)
	}
	c.JSON(http.StatusOK, gin.H{"client": s.toClientDTO(c, cl), "proxies": proxies})
}

type updateClientReq struct {
	Name    *string `json:"name"`
	Remark  *string `json:"remark"`
	Enabled *bool   `json:"enabled"`
}

func (s *Server) handleUpdateClient(c *gin.Context) {
	cl, err := s.st.GetClient(c.Param("id"))
	if err != nil {
		s.failInternal(c, err, "查询客户端失败")
		return
	}
	if cl == nil {
		fail(c, http.StatusNotFound, "not_found", "客户端不存在")
		return
	}
	var req updateClientReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请求体格式错误")
		return
	}
	name, remark, enabled := cl.Name, cl.Remark, cl.Enabled
	if req.Name != nil && *req.Name != "" {
		other, err := s.st.GetClientByName(*req.Name)
		if err != nil {
			s.failInternal(c, err, "查询客户端失败")
			return
		}
		if other != nil && other.ID != cl.ID {
			fail(c, http.StatusConflict, "name_exists", "客户端名称已存在")
			return
		}
		name = *req.Name
	}
	if req.Remark != nil {
		remark = *req.Remark
	}
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if err := s.st.UpdateClient(cl.ID, name, remark, enabled); err != nil {
		s.failInternal(c, err, "更新客户端失败")
		return
	}
	if !enabled && cl.Enabled {
		s.mgr.Kick(cl.ID, "客户端已被禁用")
	}
	s.SyncPorts()
	if err := s.mgr.Push(cl.ID); err != nil {
		s.logWarn(c, "下发客户端配置失败", err, "op", "push_client", "client", cl.ID)
	}
	s.audit(c, "client.update", "client", cl.ID, "更新客户端")
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) handleDeleteClient(c *gin.Context) {
	cl, err := s.st.GetClient(c.Param("id"))
	if err != nil {
		s.failInternal(c, err, "查询客户端失败")
		return
	}
	if cl == nil {
		fail(c, http.StatusNotFound, "not_found", "客户端不存在")
		return
	}
	s.mgr.Kick(cl.ID, "客户端已被删除")
	if err := s.st.DeleteClient(cl.ID); err != nil {
		s.failInternal(c, err, "删除客户端失败")
		return
	}
	s.SyncPorts()
	s.audit(c, "client.delete", "client", cl.ID, "删除客户端: "+cl.Name)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) handleNewToken(c *gin.Context) {
	cl, err := s.st.GetClient(c.Param("id"))
	if err != nil {
		s.failInternal(c, err, "查询客户端失败")
		return
	}
	if cl == nil {
		fail(c, http.StatusNotFound, "not_found", "客户端不存在")
		return
	}
	token := auth.RandomToken()
	expire := time.Now().Add(15 * time.Minute)
	if err := s.st.SetClientToken(cl.ID, auth.TokenHash(token), expire); err != nil {
		s.failInternal(c, err, "生成令牌失败")
		return
	}
	s.audit(c, "client.enroll_token", "client", cl.ID, "重新生成注册令牌")
	c.JSON(http.StatusOK, gin.H{"enroll_token": token, "token_expire": expire, "client_name": cl.Name})
}

func (s *Server) handleRevokeCert(c *gin.Context) {
	cl, err := s.st.GetClient(c.Param("id"))
	if err != nil {
		s.failInternal(c, err, "查询客户端失败")
		return
	}
	if cl == nil {
		fail(c, http.StatusNotFound, "not_found", "客户端不存在")
		return
	}
	if err := s.st.RevokeClientCert(cl.ID); err != nil {
		s.failInternal(c, err, "吊销证书失败")
		return
	}
	s.mgr.Kick(cl.ID, "证书已被吊销")
	s.audit(c, "client.revoke_cert", "client", cl.ID, "吊销客户端证书: "+cl.Name)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) handlePendingProxies(c *gin.Context) {
	list, err := s.st.ListProxies(c.Param("id"))
	if err != nil {
		s.failInternal(c, err, "查询失败")
		return
	}
	out := make([]*store.Proxy, 0)
	for _, p := range list {
		if p.Approval == "pending" {
			out = append(out, p)
		}
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}
