package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	webpencode "github.com/HugoSmits86/nativewebp"
	"github.com/cw-tc/server/internal/staff"
	"github.com/gin-gonic/gin"
	"golang.org/x/image/webp"
)

const coverMaxBytes = 5 << 20

var coverCodePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{2,32}$`)
var coverIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

type coverCourse struct {
	Code, Source, Status string
	Key                  sql.NullString
	Teacher              sql.NullInt64
}
type coverReview struct {
	Key      *string `json:"key"`
	Previous *string `json:"previous"`
	Status   string  `json:"status"`
	Reason   string  `json:"reason"`
}

func (s *Server) coverBase() string {
	if s.cfg == nil || s.cfg.CoverDir == "" {
		return ""
	}
	base := strings.TrimRight(s.cfg.CoverPublicBase, "/")
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || u.Scheme != "https" {
		return ""
	}
	if s.cfg.DeployEnv == "development" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1") {
		return base
	}
	if u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" {
		return ""
	}
	return base
}
func (s *Server) coverURL(code, status string, key sql.NullString, preview bool) any {
	base := s.coverBase()
	if base == "" || !key.Valid || !validCoverKey(code, key.String) {
		return nil
	}
	if status == "published" {
		return base + "/api/v1/courses/" + url.PathEscape(code) + "/cover"
	}
	if preview {
		return base + "/api/v1/course-covers/" + url.PathEscape(code) + "/preview"
	}
	return nil
}
func validCoverKey(code, key string) bool {
	if !coverCodePattern.MatchString(code) || strings.ContainsAny(key, `\:`) {
		return false
	}
	prefix := "courses/" + code + "/covers/"
	if !strings.HasPrefix(key, prefix) {
		return false
	}
	name := strings.TrimPrefix(key, prefix)
	for _, ext := range []string{".jpg", ".png", ".webp"} {
		if strings.HasSuffix(name, ext) && coverIDPattern.MatchString(strings.TrimSuffix(name, ext)) {
			return true
		}
	}
	return false
}
func (s *Server) loadCoverCourse(ctx context.Context, code string, teacherID int64) (coverCourse, error) {
	var row coverCourse
	if !coverCodePattern.MatchString(code) {
		return row, sql.ErrNoRows
	}
	q := `SELECT course_code,source,status,cover_key,teacher_id FROM course WHERE course_code=$1 AND deleted_at IS NULL`
	args := []any{code}
	if teacherID > 0 {
		q += ` AND teacher_id=$2`
		args = append(args, teacherID)
	}
	err := s.dbConn.QueryRowContext(ctx, q, args...).Scan(&row.Code, &row.Source, &row.Status, &row.Key, &row.Teacher)
	return row, err
}
func coverError(c *gin.Context, status, code int, msg string) {
	c.JSON(status, gin.H{"code": code, "data": nil, "msg": msg})
}
func coverUnavailable(c *gin.Context) { coverError(c, 503, 10904, "封面服务不可用") }
func (s *Server) coverReady(c *gin.Context) bool {
	if s.dbConn == nil || s.coverBase() == "" {
		coverUnavailable(c)
		return false
	}
	return true
}

// 审核编号采用两侧各自的 JSON 提取语法。
func (s *Server) coverReviewCountQuery() string {
	if s.cfg != nil && s.cfg.DBDriver == "postgres" {
		return `SELECT COUNT(*) FROM audit_log WHERE action='course.cover_review' AND target_id=$1 AND CAST(after->>'review_id' AS BIGINT)=$2`
	}
	return `SELECT COUNT(*) FROM audit_log WHERE action='course.cover_review' AND target_id=$1 AND CAST(json_extract(after,'$.review_id') AS INTEGER)=$2`
}
func (s *Server) coverFile(code, key string) (string, error) {
	if !validCoverKey(code, key) {
		return "", errors.New("invalid key")
	}
	root, err := filepath.Abs(s.cfg.CoverDir)
	if err != nil {
		return "", err
	}
	if info, e := os.Lstat(root); e == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("symlink")
	} else if e != nil && !os.IsNotExist(e) {
		return "", e
	}
	// 路径来自受检规范键；Lstat 逐级拒绝符号链接，避免目录逃逸。
	p := root
	for _, part := range strings.Split(key, "/") {
		p = filepath.Join(p, part)
		info, e := os.Lstat(p)
		if e == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("symlink")
		}
		if e != nil && !os.IsNotExist(e) {
			return "", e
		}
	}
	return p, nil
}
func (s *Server) storeCover(code, ext string, data []byte) (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	key := "courses/" + code + "/covers/" + hex.EncodeToString(random[:]) + "." + ext
	p, err := s.coverFile(code, key)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return "", err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(p)
	}
	return key, err
}
func coverString(k sql.NullString) *string {
	if k.Valid {
		v := k.String
		return &v
	}
	return nil
}
func (s *Server) coverAudit(ctx context.Context, tx *sql.Tx, actor staff.Staff, action, code string, before, after any, ip string) error {
	old, _ := json.Marshal(before)
	next, _ := json.Marshal(after)
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_log(actor_type,actor_id,actor_role,action,target_type,target_id,before,after,ip) VALUES('staff',$1,$2,$3,'course',$4,$5,$6,$7)`, actor.ID, string(actor.Role), action, code, string(old), string(next), ip)
	return err
}
func (s *Server) coverSwitch(c *gin.Context, actor staff.Staff, row coverCourse, key *string, action string) (bool, error) {
	tx, err := s.dbConn.BeginTx(c.Request.Context(), nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var next any
	if key != nil {
		next = *key
	}
	query := `UPDATE course SET cover_key=$1 WHERE course_code=$2 AND deleted_at IS NULL AND status=$3 AND ((cover_key=$4) OR (cover_key IS NULL AND $4 IS NULL))`
	args := []any{next, row.Code, row.Status, coverString(row.Key)}
	if actor.Role == staff.RoleTeacher {
		query += ` AND teacher_id=$5 AND source='platform' AND status IN ('proposed','building','rejected')`
		args = append(args, actor.ID)
	}
	result, err := tx.ExecContext(c.Request.Context(), query, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if n != 1 {
		return false, errors.New("conflict")
	}
	if err = s.coverAudit(c.Request.Context(), tx, actor, action, row.Code, map[string]any{"key": coverString(row.Key), "status": row.Status}, map[string]any{"key": key, "status": row.Status}, c.ClientIP()); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
func (s *Server) coverPending(c *gin.Context, actor staff.Staff, row coverCourse, key *string, reason string) (int64, error) {
	tx, err := s.dbConn.BeginTx(c.Request.Context(), nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var current sql.NullString
	var status string
	lockClause := ""
	if s.cfg != nil && s.cfg.DBDriver == "postgres" {
		lockClause = ` FOR UPDATE`
	}
	if err = tx.QueryRowContext(c.Request.Context(), `SELECT cover_key,status FROM course WHERE course_code=$1 AND deleted_at IS NULL`+lockClause, row.Code).Scan(&current, &status); err != nil || status != row.Status || !sameCoverKey(coverString(current), coverString(row.Key)) {
		return 0, errors.New("conflict")
	}
	payload, _ := json.Marshal(coverReview{Key: key, Previous: coverString(row.Key), Status: row.Status, Reason: reason})
	var id int64
	err = tx.QueryRowContext(c.Request.Context(), `INSERT INTO audit_log(actor_type,actor_id,actor_role,action,target_type,target_id,before,after,ip) VALUES('staff',$1,$2,'course.cover_review_pending','course',$3,$4,$5,$6) RETURNING id`, actor.ID, string(actor.Role), row.Code, nil, string(payload), c.ClientIP()).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}
func (s *Server) coverWrite(c *gin.Context, admin, remove bool) {
	if !s.coverReady(c) {
		return
	}
	actor := c.MustGet(staffContextKey).(staff.Staff)
	if !admin && actor.Role != staff.RoleTeacher {
		coverError(c, 403, 10702, "无权限")
		return
	}
	code := c.Param("code")
	teacherID := int64(0)
	if !admin {
		teacherID = actor.ID
	}
	row, err := s.loadCoverCourse(c.Request.Context(), code, teacherID)
	if err == sql.ErrNoRows {
		if !admin {
			if _, e := s.loadCoverCourse(c.Request.Context(), code, 0); e == nil {
				coverError(c, 403, 10702, "无权限")
				return
			}
		}
		coverError(c, 404, 10201, "课程不存在")
		return
	}
	if err != nil {
		coverUnavailable(c)
		return
	}
	if !admin && row.Source != "platform" {
		coverError(c, 403, 10702, "无权限")
		return
	}
	if row.Status == "submitted" || (!admin && !coverEditable(row.Status)) {
		coverError(c, 409, 10205, "当前状态不可修改封面")
		return
	}
	for _, field := range []string{"cover_key", "cover_url", "url", "course_code"} {
		if c.Query(field) != "" || c.PostForm(field) != "" {
			coverError(c, 400, 10001, "封面字段非法")
			return
		}
	}
	reason := ""
	if admin {
		if remove {
			var req struct {
				Reason string `json:"reason"`
			}
			if err = c.ShouldBindJSON(&req); err != nil {
				coverError(c, 400, 10001, "缺少事由")
				return
			}
			reason = strings.TrimSpace(req.Reason)
		} else {
			reason = strings.TrimSpace(c.PostForm("reason"))
		}
		if reason == "" {
			coverError(c, 400, 10001, "缺少事由")
			return
		}
	}
	var key *string
	if !remove {
		f, err := c.FormFile("file")
		if err != nil {
			coverError(c, 400, 10001, "缺少图片")
			return
		}
		if f.Size > coverMaxBytes {
			coverError(c, 413, 10206, "图片过大")
			return
		}
		src, err := f.Open()
		if err != nil {
			coverError(c, 422, 10208, "图片无法解码")
			return
		}
		data, err := io.ReadAll(io.LimitReader(src, coverMaxBytes+1))
		_ = src.Close()
		if err != nil {
			coverUnavailable(c)
			return
		}
		if len(data) > coverMaxBytes {
			coverError(c, 413, 10206, "图片过大")
			return
		}
		output, ext, codeErr := normalizeCover(data, f.Filename, f.Header.Get("Content-Type"))
		if codeErr != 0 {
			switch codeErr {
			case 415:
				coverError(c, 415, 10207, "图片格式不支持")
			default:
				coverError(c, 422, 10208, "图片无法解码")
			}
			return
		}
		value, e := s.storeCover(row.Code, ext, output)
		if e != nil {
			coverUnavailable(c)
			return
		}
		key = &value
	} else if !row.Key.Valid {
		if admin && !coverEditable(row.Status) {
			id, e := s.coverPending(c, actor, row, nil, reason)
			if e != nil {
				coverUnavailable(c)
				return
			}
			c.JSON(202, envelope{Code: 0, Data: gin.H{"course_code": row.Code, "cover_url": nil, "changed": false, "review_id": id}})
			return
		}
		result := gin.H{"course_code": row.Code, "cover_url": nil, "changed": false}
		if admin {
			result["review_id"] = nil
		}
		c.JSON(200, envelope{Code: 0, Data: result})
		return
	}
	if admin && !coverEditable(row.Status) {
		id, e := s.coverPending(c, actor, row, key, reason)
		if e != nil {
			coverUnavailable(c)
			return
		}
		c.JSON(202, envelope{Code: 0, Data: gin.H{"course_code": row.Code, "cover_url": s.coverURL(row.Code, row.Status, row.Key, true), "changed": false, "review_id": id}})
		return
	}
	action := "course.cover_upload"
	if remove {
		action = "course.cover_remove"
	} else if row.Key.Valid {
		action = "course.cover_replace"
	}
	_, err = s.coverSwitch(c, actor, row, key, action)
	if err != nil {
		coverError(c, 409, 10205, "封面状态已变化")
		return
	}
	var current sql.NullString
	if key != nil {
		current = sql.NullString{String: *key, Valid: true}
	}
	result := gin.H{"course_code": row.Code, "cover_url": s.coverURL(row.Code, row.Status, current, true), "changed": true}
	if admin {
		result["review_id"] = nil
	}
	c.JSON(200, envelope{Code: 0, Data: result})
}
func coverEditable(status string) bool {
	return status == "proposed" || status == "building" || status == "rejected"
}
func (s *Server) teacherCoverPut(c *gin.Context)    { s.coverWrite(c, false, false) }
func (s *Server) teacherCoverDelete(c *gin.Context) { s.coverWrite(c, false, true) }
func (s *Server) adminCoverPut(c *gin.Context)      { s.coverWrite(c, true, false) }
func (s *Server) adminCoverDelete(c *gin.Context)   { s.coverWrite(c, true, true) }

func normalizeCover(data []byte, name, mime string) ([]byte, string, int) {
	ext := ""
	switch {
	case strings.HasSuffix(strings.ToLower(name), ".jpg"), strings.HasSuffix(strings.ToLower(name), ".jpeg"):
		ext = "jpg"
	case strings.HasSuffix(strings.ToLower(name), ".png"):
		ext = "png"
	case strings.HasSuffix(strings.ToLower(name), ".webp"):
		ext = "webp"
	default:
		return nil, "", 415
	}
	if len(data) == 0 {
		return nil, "", 422
	}
	if ext == "png" && bytes.Contains(data, []byte("acTL")) {
		return nil, "", 422
	}
	kind := http.DetectContentType(data)
	expected := map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp"}[ext]
	if mime != expected || kind != expected {
		return nil, "", 415
	}
	if ext == "webp" && !staticWebP(data) {
		return nil, "", 422
	}
	var cfg image.Config
	var format string
	var err error
	if ext == "webp" {
		cfg, err = webp.DecodeConfig(bytes.NewReader(data))
		format = "webp"
	} else {
		cfg, format, err = image.DecodeConfig(bytes.NewReader(data))
	}
	if err != nil {
		return nil, "", 422
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 || int64(cfg.Width)*int64(cfg.Height) > 16777216 {
		return nil, "", 422
	}
	if (ext == "jpg" && format != "jpeg") || (ext != "jpg" && ext != format) {
		return nil, "", 415
	}
	var img image.Image
	if ext == "webp" {
		img, err = webp.Decode(bytes.NewReader(data))
	} else {
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, "", 422
	}
	var out bytes.Buffer
	if ext == "jpg" {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 85})
	} else if ext == "webp" {
		err = webpencode.Encode(&out, img, nil)
	} else {
		err = png.Encode(&out, img)
	}
	if err != nil {
		return nil, "", 422
	}
	return out.Bytes(), ext, 0
}

// 检查完整 RIFF 长度与块边界；动画和携带原图元数据的容器须拒绝。
func staticWebP(data []byte) bool {
	if len(data) < 20 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" || uint64(binary.LittleEndian.Uint32(data[4:8]))+8 != uint64(len(data)) {
		return false
	}
	seenImage := false
	for offset := 12; offset < len(data); {
		if len(data)-offset < 8 {
			return false
		}
		kind := string(data[offset : offset+4])
		size := uint64(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		if size > uint64(len(data)-offset-8) {
			return false
		}
		if kind == "ANIM" || kind == "ANMF" {
			return false
		}
		if kind == "VP8X" {
			if size != 10 || data[offset+8]&0x02 != 0 {
				return false
			}
		} else if kind == "VP8 " || kind == "VP8L" {
			if seenImage {
				return false
			}
			seenImage = true
		} else if kind != "EXIF" && kind != "XMP " && kind != "ICCP" {
			return false
		}
		offset += 8 + int(size) + int(size&1)
		if offset > len(data) {
			return false
		}
	}
	return seenImage
}
func (s *Server) coverReviewRow(ctx context.Context, code string, id int64) (coverReview, int64, error) {
	var raw string
	var actorID int64
	var pending coverReview
	err := s.dbConn.QueryRowContext(ctx, `SELECT after,actor_id FROM audit_log WHERE id=$1 AND target_id=$2 AND action='course.cover_review_pending'`, id, code).Scan(&raw, &actorID)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &pending)
	}
	return pending, actorID, err
}
func (s *Server) adminCoverReview(c *gin.Context) {
	if !s.coverReady(c) {
		return
	}
	actor := c.MustGet(staffContextKey).(staff.Staff)
	id, e := strconv.ParseInt(c.Param("reviewId"), 10, 64)
	if e != nil || id < 1 {
		coverError(c, 400, 10002, "复核编号非法")
		return
	}
	var req struct {
		Verdict string `json:"verdict"`
		Reason  string `json:"reason"`
		Confirm bool   `json:"confirm"`
	}
	if c.ShouldBindJSON(&req) != nil || (req.Verdict != "approved" && req.Verdict != "rejected") || !req.Confirm || strings.TrimSpace(req.Reason) == "" {
		coverError(c, 400, 10001, "复核结论、事由与确认必填")
		return
	}
	pending, submitter, e := s.coverReviewRow(c.Request.Context(), c.Param("code"), id)
	if e != nil {
		coverError(c, 404, 10201, "候审记录不存在")
		return
	}
	if submitter == actor.ID {
		coverError(c, 403, 10702, "不可复核本人提交的封面")
		return
	}
	var reviewed int
	if e = s.dbConn.QueryRowContext(c.Request.Context(), s.coverReviewCountQuery(), c.Param("code"), id).Scan(&reviewed); e != nil {
		coverUnavailable(c)
		return
	}
	if reviewed != 0 {
		coverError(c, 409, 10205, "候审记录已复核")
		return
	}
	tx, e := s.dbConn.BeginTx(c.Request.Context(), nil)
	if e != nil {
		coverUnavailable(c)
		return
	}
	defer tx.Rollback()
	lockClause := ""
	if s.cfg != nil && s.cfg.DBDriver == "postgres" {
		lockClause = ` FOR UPDATE`
	}
	var row coverCourse
	e = tx.QueryRowContext(c.Request.Context(), `SELECT course_code,source,status,cover_key,teacher_id FROM course WHERE course_code=$1 AND deleted_at IS NULL`+lockClause, c.Param("code")).Scan(&row.Code, &row.Source, &row.Status, &row.Key, &row.Teacher)
	if e != nil || row.Status != pending.Status || !sameCoverKey(coverString(row.Key), pending.Previous) {
		coverError(c, 409, 10205, "封面状态已变化")
		return
	}
	if req.Verdict == "approved" {
		var next any
		if pending.Key != nil {
			if !validCoverKey(row.Code, *pending.Key) {
				coverError(c, 409, 10205, "候审图片非法")
				return
			}
			p, pathErr := s.coverFile(row.Code, *pending.Key)
			if pathErr != nil {
				coverUnavailable(c)
				return
			}
			if _, pathErr = os.Stat(p); pathErr != nil {
				coverUnavailable(c)
				return
			}
			next = *pending.Key
		}
		res, e := tx.ExecContext(c.Request.Context(), `UPDATE course SET cover_key=$1 WHERE course_code=$2 AND deleted_at IS NULL AND status=$3 AND ((cover_key=$4) OR (cover_key IS NULL AND $4 IS NULL))`, next, row.Code, row.Status, pending.Previous)
		if e != nil {
			coverUnavailable(c)
			return
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			coverError(c, 409, 10205, "封面状态已变化")
			return
		}
	}
	after, _ := json.Marshal(map[string]any{"review_id": id, "verdict": req.Verdict, "reason": req.Reason, "key": pending.Key, "reviewed_at": time.Now().UTC().Format(time.RFC3339)})
	_, e = tx.ExecContext(c.Request.Context(), `INSERT INTO audit_log(actor_type,actor_id,actor_role,action,target_type,target_id,after,ip) VALUES('staff',$1,$2,'course.cover_review','course',$3,$4,$5)`, actor.ID, string(actor.Role), row.Code, string(after), c.ClientIP())
	if e != nil {
		coverError(c, 409, 10205, "候审记录已复核")
		return
	}
	if req.Verdict == "approved" {
		e = s.coverAudit(c.Request.Context(), tx, actor, "course.cover_replace", row.Code, map[string]any{"key": pending.Previous}, map[string]any{"key": pending.Key}, c.ClientIP())
		if e != nil {
			coverUnavailable(c)
			return
		}
	}
	if e = tx.Commit(); e != nil {
		coverUnavailable(c)
		return
	}
	current := row.Key
	if req.Verdict == "approved" {
		current = sql.NullString{}
		if pending.Key != nil {
			current = sql.NullString{String: *pending.Key, Valid: true}
		}
	}
	c.JSON(200, envelope{Code: 0, Data: gin.H{"course_code": row.Code, "cover_url": s.coverURL(row.Code, row.Status, current, true), "changed": req.Verdict == "approved" && !sameCoverKey(coverString(row.Key), pending.Key), "review_id": id}})
}
func sameCoverKey(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
func (s *Server) coverImage(c *gin.Context, mode string) {
	if mode == "public" {
		c.Header("Cache-Control", "public, max-age=0, must-revalidate")
	} else {
		c.Header("Cache-Control", "private, no-store")
		c.Header("Vary", "Cookie, Authorization")
	}
	if !s.coverReady(c) {
		return
	}
	code := c.Param("code")
	row, e := s.loadCoverCourse(c.Request.Context(), code, 0)
	if e != nil {
		coverError(c, 404, 10201, "课程不存在")
		return
	}
	key := coverString(row.Key)
	var previewStudentID *int64
	if mode == "public" {
		if row.Status != "published" {
			coverError(c, 404, 10201, "封面不存在")
			return
		}
	} else if mode == "review" {
		id, e := strconv.ParseInt(c.Param("reviewId"), 10, 64)
		if e != nil {
			coverError(c, 400, 10002, "编号非法")
			return
		}
		pending, _, e := s.coverReviewRow(c.Request.Context(), code, id)
		if e != nil {
			coverError(c, 404, 10201, "候审记录不存在")
			return
		}
		var reviewed int
		if e = s.dbConn.QueryRowContext(c.Request.Context(), s.coverReviewCountQuery(), code, id).Scan(&reviewed); e != nil {
			coverUnavailable(c)
			return
		}
		if reviewed != 0 || pending.Status != row.Status || !sameCoverKey(pending.Previous, coverString(row.Key)) {
			coverError(c, 404, 10201, "候审记录不存在")
			return
		}
		key = pending.Key
	} else {
		var authorized bool
		previewStudentID, authorized = s.coverPreviewAuthorized(c, row)
		if !authorized {
			return
		}
	}
	if key == nil {
		coverError(c, 404, 10201, "封面不存在")
		return
	}
	p, e := s.coverFile(code, *key)
	if e != nil {
		coverError(c, 404, 10201, "封面不存在")
		return
	}
	b, e := os.ReadFile(p)
	if e != nil {
		coverUnavailable(c)
		return
	}
	if mode == "public" {
		etag := fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(*key)))
		c.Header("Cache-Control", "public, max-age=0, must-revalidate")
		c.Header("ETag", etag)
		if c.GetHeader("If-None-Match") == etag {
			c.Status(304)
			return
		}
	} else {
		c.Header("Cache-Control", "private, no-store")
		c.Header("Vary", "Cookie, Authorization")
	}
	if mode == "preview" && previewStudentID != nil {
		var courseID int64
		if e = s.dbConn.QueryRowContext(c.Request.Context(), `SELECT id FROM course WHERE course_code=$1 AND deleted_at IS NULL`, code).Scan(&courseID); e != nil || !s.hasActiveEntitlement(c.Request.Context(), *previewStudentID, courseID) {
			coverError(c, 403, 10702, "无权限")
			return
		}
	}
	c.Data(200, http.DetectContentType(b), b)
}
func (s *Server) coverPreviewAuthorized(c *gin.Context, row coverCourse) (*int64, bool) {
	token := bearerToken(c)
	if token != "" {
		st, e := staff.Authenticate(c.Request.Context(), s.dbConn, token, time.Now().UTC())
		if e == nil {
			if st.Role == staff.RoleAdminOps || st.Role == staff.RoleAdminSuper || (st.Role == staff.RoleTeacher && row.Source == "platform" && row.Teacher.Valid && row.Teacher.Int64 == st.ID) {
				return nil, true
			}
			coverError(c, 403, 10702, "无权限")
			return nil, false
		}
	}
	if s.identity != nil {
		if token == "" {
			cookie, e := c.Cookie("cw_tc_sid")
			if e == nil {
				token = cookie
			}
		}
		if token != "" {
			student, e := s.identity.Authenticate(c.Request.Context(), token, time.Now().UTC())
			if e == nil {
				studentID := student.ID
				return &studentID, true
			}
		}
	}
	coverError(c, 401, 10701, "未认证")
	return nil, false
}
func (s *Server) publicCoverImage(c *gin.Context) {
	c.Params = append(c.Params, gin.Param{Key: "code", Value: c.Param("courseCode")})
	s.coverImage(c, "public")
}
func (s *Server) previewCoverImage(c *gin.Context) { s.coverImage(c, "preview") }
func (s *Server) reviewCoverImage(c *gin.Context)  { s.coverImage(c, "review") }
