package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"ptunnel/internal/sqllog"
)

// handleListSQLLogs 查询某天的 SQL 审计日志（默认今天），支持 IP/MAC/应用/关键字过滤。
func (s *Server) handleListSQLLogs(c *gin.Context) {
	if s.sqlw == nil {
		c.JSON(http.StatusOK, gin.H{"items": []sqllog.Record{}, "total": 0, "enabled": false,
			"message": "SQL 语句审计未启用（audit.sql_log_enabled: false）"})
		return
	}
	f := sqllog.Filter{
		Date:    c.Query("date"),
		IP:      c.Query("ip"),
		MAC:     c.Query("mac"),
		App:     c.Query("app"),
		Keyword: c.Query("keyword"),
	}
	f.Page, _ = strconv.Atoi(c.DefaultQuery("page", "1"))
	f.Size, _ = strconv.Atoi(c.DefaultQuery("size", "50"))

	// 日期格式属于用户输入，先做校验，避免把底层解析错误透给前端
	if d := strings.TrimSpace(f.Date); d != "" {
		if _, err := time.Parse("2006-01-02", d); err != nil {
			fail(c, http.StatusBadRequest, "invalid_query", "日期格式应为 YYYY-MM-DD")
			return
		}
	}

	s.sqlw.Flush() // 让当天刚写入的语句立即可查
	items, total, err := s.sqlw.List(f)
	if err != nil {
		s.failInternal(c, err, "查询 SQL 审计失败")
		return
	}
	date := strings.TrimSpace(f.Date)
	if date == "" {
		date = s.sqlw.Today()
	}
	c.JSON(http.StatusOK, gin.H{
		"items":   items,
		"total":   total,
		"date":    date,
		"enabled": true,
		"dropped": s.sqlw.Dropped(),
	})
}

// handleSQLLogDates 返回有日志的日期列表（新→旧），供前端日期选择。
func (s *Server) handleSQLLogDates(c *gin.Context) {
	if s.sqlw == nil {
		c.JSON(http.StatusOK, gin.H{"items": []string{}, "enabled": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"items":   s.sqlw.Dates(),
		"today":   s.sqlw.Today(),
		"enabled": true,
	})
}
