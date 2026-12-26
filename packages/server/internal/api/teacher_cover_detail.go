package api

import (
	"database/sql"
	"net/http"

	"github.com/cw-tc/server/internal/staff"
	"github.com/gin-gonic/gin"
)

// 教师详情仅从归属查询读取，响应只包含课程展示白名单。
func (s *Server) teacherCourseDetail(c *gin.Context) {
	if s.dbConn == nil {
		coverUnavailable(c)
		return
	}
	st := c.MustGet(staffContextKey).(staff.Staff)
	var code, name, source, status string
	var intro sql.NullString
	var key sql.NullString
	var price int64
	err := s.dbConn.QueryRowContext(c.Request.Context(), `SELECT course_code,name,source,status,intro,price_cents,cover_key FROM course WHERE course_code=$1 AND teacher_id=$2 AND deleted_at IS NULL AND source='platform'`, c.Param("code"), st.ID).Scan(&code, &name, &source, &status, &intro, &price, &key)
	if err == sql.ErrNoRows {
		coverError(c, http.StatusForbidden, 10702, "无权限")
		return
	}
	if err != nil {
		coverUnavailable(c)
		return
	}
	c.JSON(http.StatusOK, envelope{Code: 0, Data: gin.H{"course_code": code, "name": name, "source": source, "status": status, "intro": nullableString(intro), "price_cents": price, "cover_url": s.coverURL(code, status, key, true)}})
}
