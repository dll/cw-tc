package api

import (
	"database/sql"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

// 课程封面容量与格式约束（封面是宣传素材，不需要大图）。
const (
	coverUploadLimit = 5 << 20 // 5 MiB
)

// coverExtensions 允许的封面扩展名 → 落盘扩展名（统一小写）。
var coverExtensions = map[string]string{
	".jpg":  ".jpg",
	".jpeg": ".jpg",
	".png":  ".png",
	".webp": ".webp",
}

// coverURL 由 cover_key 推导公开访问地址；未设置时返回空串。
func coverURL(courseCode, coverKey string) string {
	if coverKey == "" || courseCode == "" {
		return ""
	}
	return "/api/v1/courses/" + courseCode + "/cover"
}

// publicCourseCover GET /courses/:courseCode/cover —— 公开封面图（宣传素材，无需鉴权）。
func (s *Server) publicCourseCover(c *gin.Context) {
	if s.dbConn == nil || s.cfg == nil || s.cfg.ContentDir == "" {
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "课程数据不可用"})
		return
	}
	var coverKey string
	err := s.dbConn.QueryRowContext(c.Request.Context(),
		`SELECT cover_key FROM course WHERE course_code = $1 AND deleted_at IS NULL`, c.Param("courseCode")).Scan(&coverKey)
	if err == sql.ErrNoRows || (err == nil && coverKey == "") {
		c.JSON(http.StatusNotFound, envelope{Code: 10404, Msg: "课程封面未设置"})
		return
	} else if err != nil {
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "课程数据不可用"})
		return
	}
	base := filepath.Clean(s.cfg.ContentDir)
	target := filepath.Join(base, filepath.FromSlash(coverKey))
	if !strings.HasPrefix(filepath.Clean(target), base+string(filepath.Separator)) {
		c.JSON(http.StatusForbidden, envelope{Code: 10703, Msg: "非法路径"})
		return
	}
	if _, err := os.Stat(target); err != nil {
		c.JSON(http.StatusNotFound, envelope{Code: 10404, Msg: "封面文件不可用"})
		return
	}
	// 封面是可替换的宣传图，短缓存 + 允许中间层缓存，重新上传后 5 分钟内自然刷新。
	c.Header("Cache-Control", "public, max-age=300")
	c.File(target)
}

// teacherUploadCover POST /teacher/courses/:code/cover —— 教师为自己的课程上传封面。
func (s *Server) teacherUploadCover(c *gin.Context) {
	info, ok := s.loadTeacherCourse(c, c.Param("code"))
	if !ok {
		return
	}
	if !teacherEditable(info) {
		c.JSON(http.StatusConflict, envelope{Code: 10409, Msg: "当前状态不可编辑内容"})
		return
	}
	s.saveCourseCover(c, info.ID, c.Param("code"))
}

// adminUploadCourseCover POST /admin/courses/:code/cover —— 管理员为任意课程上传封面（不受课程状态限制）。
func (s *Server) adminUploadCourseCover(c *gin.Context) {
	var courseID int64
	err := s.dbConn.QueryRowContext(c.Request.Context(),
		`SELECT id FROM course WHERE course_code = $1 AND deleted_at IS NULL`, c.Param("code")).Scan(&courseID)
	if err == sql.ErrNoRows {
		c.JSON(http.StatusNotFound, envelope{Code: 10404, Msg: "课程不存在"})
		return
	} else if err != nil {
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "课程读取失败"})
		return
	}
	s.saveCourseCover(c, courseID, c.Param("code"))
}

// saveCourseCover 落盘并登记封面；教师端与管理员端共用同一套校验。
func (s *Server) saveCourseCover(c *gin.Context, courseID int64, code string) {
	if s.cfg == nil || s.cfg.ContentDir == "" {
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "内容目录未配置"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, coverUploadLimit)
	if err := c.Request.ParseMultipartForm(8 << 20); err != nil {
		c.JSON(http.StatusBadRequest, envelope{Code: 10001, Msg: "封面过大或格式错误（上限 5MB）"})
		return
	}
	fileHeader, err := c.FormFile("file")
	if err != nil || fileHeader.Size <= 0 {
		c.JSON(http.StatusBadRequest, envelope{Code: 10001, Msg: "请选择封面图片"})
		return
	}
	filename := filepath.Base(strings.ReplaceAll(fileHeader.Filename, "\\", "/"))
	ext, ok := coverExtensions[strings.ToLower(filepath.Ext(filename))]
	if !ok {
		c.JSON(http.StatusBadRequest, envelope{Code: 10001, Msg: "封面仅支持 jpg / png / webp"})
		return
	}
	// 同一课程固定一份封面文件名，重复上传即覆盖（避免历史文件堆积与引用歧义）。
	storageKey := "covers/" + code + ext
	localPath := filepath.Join(s.cfg.ContentDir, filepath.FromSlash(storageKey))
	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "封面保存失败"})
		return
	}
	source, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, envelope{Code: 10001, Msg: "封面读取失败"})
		return
	}
	defer source.Close()
	target, err := os.Create(localPath)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "封面保存失败"})
		return
	}
	written, copyErr := io.Copy(target, source)
	// 先 fsync 再关闭，确保对外可见的文件是完整内容（避免读到半写文件）。
	syncErr := target.Sync()
	closeErr := target.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || written == 0 {
		_ = os.Remove(localPath)
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "封面保存失败"})
		return
	}
	if _, err := s.dbConn.ExecContext(c.Request.Context(),
		`UPDATE course SET cover_key = $1 WHERE id = $2`, storageKey, courseID); err != nil {
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "封面写入失败"})
		return
	}
	s.touchTeacherCourse(c, courseID)
	c.JSON(http.StatusOK, envelope{Code: 0, Data: gin.H{
		"cover_key":  storageKey,
		"cover_url":  coverURL(code, storageKey),
		"size_bytes": written,
	}})
}

// teacherDeleteCover DELETE /teacher/courses/:code/cover —— 清除封面（文件保留，便于回滚）。
func (s *Server) teacherDeleteCover(c *gin.Context) {
	info, ok := s.loadTeacherCourse(c, c.Param("code"))
	if !ok {
		return
	}
	if !teacherEditable(info) {
		c.JSON(http.StatusConflict, envelope{Code: 10409, Msg: "当前状态不可编辑内容"})
		return
	}
	s.clearCourseCover(c, info.ID)
}

// adminDeleteCourseCover DELETE /admin/courses/:code/cover —— 管理员清除封面。
func (s *Server) adminDeleteCourseCover(c *gin.Context) {
	var courseID int64
	err := s.dbConn.QueryRowContext(c.Request.Context(),
		`SELECT id FROM course WHERE course_code = $1 AND deleted_at IS NULL`, c.Param("code")).Scan(&courseID)
	if err == sql.ErrNoRows {
		c.JSON(http.StatusNotFound, envelope{Code: 10404, Msg: "课程不存在"})
		return
	} else if err != nil {
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "课程读取失败"})
		return
	}
	s.clearCourseCover(c, courseID)
}

func (s *Server) clearCourseCover(c *gin.Context, courseID int64) {
	if _, err := s.dbConn.ExecContext(c.Request.Context(),
		`UPDATE course SET cover_key = '' WHERE id = $1`, courseID); err != nil {
		c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "封面清除失败"})
		return
	}
	s.touchTeacherCourse(c, courseID)
	c.JSON(http.StatusOK, envelope{Code: 0, Data: gin.H{"cover_key": "", "cover_url": ""}})
}
