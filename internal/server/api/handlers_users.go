package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"ptunnel/internal/auth"
)

func (s *Server) handleListUsers(c *gin.Context) {
	list, err := s.st.ListUsers()
	if err != nil {
		s.failInternal(c, err, "查询用户失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": list, "total": len(list)})
}

type createUserReq struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
	Role     string `json:"role"`
}

func (s *Server) handleCreateUser(c *gin.Context) {
	var req createUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请填写用户名与口令")
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" || len(username) > 64 {
		fail(c, http.StatusBadRequest, "invalid_username", "用户名不能为空且不超过 64 个字符")
		return
	}
	if len(req.Password) < 8 {
		fail(c, http.StatusBadRequest, "invalid_password", "口令至少 8 位")
		return
	}
	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role == "" {
		role = "user"
	}
	if role != "user" && role != "admin" {
		fail(c, http.StatusBadRequest, "invalid_role", "角色仅支持 admin 或 user")
		return
	}
	existing, err := s.st.GetUserByName(username)
	if err != nil {
		s.failInternal(c, err, "查询用户失败")
		return
	}
	if existing != nil {
		fail(c, http.StatusConflict, "username_exists", "用户名已存在")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.failInternalWith(c, http.StatusInternalServerError, "hash_failed", "生成口令哈希失败", err, "op", "hash_password")
		return
	}
	if err := s.st.CreateUser(username, hash, role); err != nil {
		s.failInternal(c, err, "创建用户失败")
		return
	}
	user, err := s.st.GetUserByName(username)
	if err != nil {
		s.failInternal(c, err, "查询用户失败")
		return
	}
	s.audit(c, "user.create", "user", username, "新建用户，角色: "+role)
	c.JSON(http.StatusOK, gin.H{"user": user})
}

type updateUserReq struct {
	Enabled *bool `json:"enabled"`
}

func (s *Server) handleUpdateUser(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	user, err := s.st.GetUserByID(id)
	if err != nil {
		s.failInternal(c, err, "查询用户失败")
		return
	}
	if user == nil {
		fail(c, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	var req updateUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请求体格式错误")
		return
	}
	if req.Enabled == nil {
		fail(c, http.StatusBadRequest, "invalid_body", "缺少 enabled 字段")
		return
	}
	if !*req.Enabled {
		if user.ID == currentUser(c).ID {
			fail(c, http.StatusBadRequest, "cannot_disable_self", "不能禁用当前登录账号")
			return
		}
		if user.Role == "admin" {
			n, err := s.st.CountAdmins()
			if err != nil {
				s.failInternal(c, err, "查询管理员数量失败")
				return
			}
			if n <= 1 {
				fail(c, http.StatusBadRequest, "last_admin", "不能禁用最后一个管理员")
				return
			}
		}
	}
	if err := s.st.SetUserEnabled(id, *req.Enabled); err != nil {
		s.failInternal(c, err, "更新用户失败")
		return
	}
	if !*req.Enabled {
		s.sess.RevokeUser(id)
	}
	s.audit(c, "user.update", "user", user.Username, fmt.Sprintf("启用状态: %v", *req.Enabled))
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type resetUserPasswordReq struct {
	Password string `json:"password" binding:"required"`
}

func (s *Server) handleResetUserPassword(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	user, err := s.st.GetUserByID(id)
	if err != nil {
		s.failInternal(c, err, "查询用户失败")
		return
	}
	if user == nil {
		fail(c, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	var req resetUserPasswordReq
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Password) < 8 {
		fail(c, http.StatusBadRequest, "invalid_password", "口令至少 8 位")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.failInternalWith(c, http.StatusInternalServerError, "hash_failed", "生成口令哈希失败", err, "op", "hash_password")
		return
	}
	if err := s.st.UpdateUserPasswordByID(id, hash); err != nil {
		s.failInternal(c, err, "重置口令失败")
		return
	}
	s.sess.RevokeUser(id)
	s.audit(c, "user.reset_password", "user", user.Username, "重置用户口令")
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) handleDeleteUser(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	user, err := s.st.GetUserByID(id)
	if err != nil {
		s.failInternal(c, err, "查询用户失败")
		return
	}
	if user == nil {
		fail(c, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	if user.ID == currentUser(c).ID {
		fail(c, http.StatusBadRequest, "cannot_delete_self", "不能删除当前登录账号")
		return
	}
	if user.Role == "admin" {
		n, err := s.st.CountAdmins()
		if err != nil {
			s.failInternal(c, err, "查询管理员数量失败")
			return
		}
		if n <= 1 {
			fail(c, http.StatusBadRequest, "last_admin", "不能删除最后一个管理员")
			return
		}
	}
	if err := s.st.DeleteUser(id); err != nil {
		s.failInternal(c, err, "删除用户失败")
		return
	}
	s.sess.RevokeUser(id)
	s.audit(c, "user.delete", "user", user.Username, "删除用户")
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleGetUserClients 返回某用户被授权的内网客户端 ID。
func (s *Server) handleGetUserClients(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	user, err := s.st.GetUserByID(id)
	if err != nil {
		s.failInternal(c, err, "查询用户失败")
		return
	}
	if user == nil {
		fail(c, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	ids, err := s.st.ListUserClientAccess(id)
	if err != nil {
		s.failInternal(c, err, "查询授权失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"client_ids": ids})
}

type setUserClientsReq struct {
	ClientIDs []string `json:"client_ids"`
}

// handlePutUserClients 全量替换某用户被授权的内网客户端。
func (s *Server) handlePutUserClients(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	user, err := s.st.GetUserByID(id)
	if err != nil {
		s.failInternal(c, err, "查询用户失败")
		return
	}
	if user == nil {
		fail(c, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	var req setUserClientsReq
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
			s.failInternal(c, err, "查询客户端失败")
			return
		}
		if cl == nil || cl.Kind != "agent" {
			fail(c, http.StatusBadRequest, "invalid_client", "只能授权内网客户端（kind=agent）")
			return
		}
		seen[cid] = true
		cleaned = append(cleaned, cid)
	}
	if err := s.st.SetUserClientAccess(id, cleaned); err != nil {
		s.failInternal(c, err, "保存授权失败")
		return
	}
	s.audit(c, "user.grant", "user", user.Username, fmt.Sprintf("更新客户端授权，共 %d 个", len(cleaned)))
	c.JSON(http.StatusOK, gin.H{"ok": true, "client_ids": cleaned})
}

func parseIDParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(c, http.StatusBadRequest, "invalid_id", "ID 非法")
		return 0, false
	}
	return id, true
}