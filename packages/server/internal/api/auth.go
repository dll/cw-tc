package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/cw-tc/server/internal/identity"
	"github.com/cw-tc/server/internal/redact"
	"github.com/gin-gonic/gin"
)

const studentContextKey = "student"

func authRequired(service *identity.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := ""
		if cookie, err := c.Cookie("cw_tc_sid"); err == nil {
			token = cookie
		}
		if token == "" {
			header := c.GetHeader("Authorization")
			if strings.HasPrefix(header, "Bearer ") {
				token = strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
			}
		}
		if service == nil || token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, envelope{Code: 10701, Msg: "未认证"})
			return
		}
		student, err := service.Authenticate(c.Request.Context(), token, time.Now().UTC())
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, envelope{Code: 10701, Msg: "未认证"})
			return
		}
		c.Set(studentContextKey, student)
		c.Next()
	}
}

// optionalAuth 解析登录态但**不强制**：有有效 token 就注入学员，无效/缺失则按游客继续。
// 仅用于对外只读且下游自己会判定游客边界的接口（如试学讲次资源），
// 不能替代 authRequired —— 需要身份的接口必须继续用 authRequired。
func optionalAuth(service *identity.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := ""
		if cookie, err := c.Cookie("cw_tc_sid"); err == nil {
			token = cookie
		}
		if token == "" {
			header := c.GetHeader("Authorization")
			if strings.HasPrefix(header, "Bearer ") {
				token = strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
			}
		}
		if service != nil && token != "" {
			if student, err := service.Authenticate(c.Request.Context(), token, time.Now().UTC()); err == nil {
				c.Set(studentContextKey, student)
			}
		}
		c.Next()
	}
}

// currentStudent 取当前登录学员；游客返回 ok=false（student 字段为零值）。
func currentStudent(c *gin.Context) (identity.Student, bool) {
	value, exists := c.Get(studentContextKey)
	if !exists {
		return identity.Student{}, false
	}
	student, ok := value.(identity.Student)
	if !ok || student.ID <= 0 {
		return identity.Student{}, false
	}
	return student, true
}

func (s *Server) me(c *gin.Context) {
	value, exists := c.Get(studentContextKey)
	if !exists {
		c.JSON(http.StatusUnauthorized, envelope{Code: 10701, Msg: "未认证"})
		return
	}
	student := value.(identity.Student)
	masked, _ := s.identity.MaskedIDCard(c.Request.Context(), student.ID)
	c.JSON(http.StatusOK, envelope{Code: 0, Data: gin.H{
		"student_no":        student.StudentNo,
		"name":              student.Name,
		"phone":             redact.Phone(student.Phone),
		"identity_masked":   masked,
		"identity_verified": masked != "",
	}})
}
