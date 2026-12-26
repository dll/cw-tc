package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	webpencode "github.com/HugoSmits86/nativewebp"
	"github.com/cw-tc/server/internal/config"
	"github.com/cw-tc/server/internal/platform/db"

	"github.com/cw-tc/server/migrations"
)

func coverTestServer(t *testing.T) (*Server, *sql.DB, string) {
	t.Helper()
	ctx := context.Background()
	database, err := db.Open(ctx, db.DialectSQLite, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err = db.ApplyMigrations(ctx, database, migrations.FS, db.DialectSQLite); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg := &config.Config{DeployEnv: "development", DBDriver: "sqlite", CoverDir: root, CoverPublicBase: "https://localhost"}
	s := NewWithDatabase(cfg, database)
	if _, err = database.Exec(`INSERT INTO course(course_code,source,name,line,status,price_cents,content_version) VALUES('COVER01','upstream','样例课程','main','published',0,1)`); err != nil {
		t.Fatal(err)
	}
	return s, database, root
}
func coverRequest(s *Server, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	s.Router().ServeHTTP(w, r)
	return w
}
func TestCoverMigrationAndPublicCache(t *testing.T) {
	s, database, _ := coverTestServer(t)
	var key sql.NullString
	if err := database.QueryRow(`SELECT cover_key FROM course WHERE course_code='COVER01'`).Scan(&key); err != nil || key.Valid {
		t.Fatalf("旧课程默认封面: %v %v", key, err)
	}
	for _, path := range []string{"/api/v1/courses", "/api/v1/courses/COVER01"} {
		response := coverRequest(s, "GET", path, "")
		if response.Code != 200 {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body.String())
		}
		var payload map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		data, ok := payload["data"].(map[string]any)
		if !ok {
			t.Fatalf("%s 缺少数据", path)
		}
		if path == "/api/v1/courses" {
			items, ok := data["items"].([]any)
			if !ok || len(items) != 1 {
				t.Fatalf("课程列表异常: %v", data)
			}
			data, ok = items[0].(map[string]any)
			if !ok {
				t.Fatalf("课程项异常: %v", items[0])
			}
		}
		if _, exists := data["cover_url"]; !exists || data["cover_url"] != nil {
			t.Fatalf("%s 默认封面须显式 null: %v", path, data["cover_url"])
		}
		if _, exists := data["cover_key"]; exists {
			t.Fatalf("%s 不得公开对象键", path)
		}
	}
	noImage := coverRequest(s, "GET", "/api/v1/courses/COVER01/cover", "")
	if noImage.Code != 404 {
		t.Fatalf("缺图: %d %s", noImage.Code, noImage.Body.String())
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	first, err := s.storeCover("COVER01", "png", encoded.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`UPDATE course SET cover_key=$1 WHERE course_code='COVER01'`, first); err != nil {
		t.Fatal(err)
	}
	w := coverRequest(s, "GET", "/api/v1/courses/COVER01/cover", "")
	if w.Code != 200 || w.Header().Get("ETag") == "" || w.Header().Get("Cache-Control") != "public, max-age=0, must-revalidate" {
		t.Fatalf("公开图: %d %s", w.Code, w.Body.String())
	}
	second, err := s.storeCover("COVER01", "png", encoded.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`UPDATE course SET cover_key=$1 WHERE course_code='COVER01'`, second); err != nil {
		t.Fatal(err)
	}
	replacement := httptest.NewRequest("GET", "/api/v1/courses/COVER01/cover", nil)
	replacement.Header.Set("If-None-Match", w.Header().Get("ETag"))
	fresh := httptest.NewRecorder()
	s.Router().ServeHTTP(fresh, replacement)
	if fresh.Code != 200 || fresh.Header().Get("ETag") == w.Header().Get("ETag") {
		t.Fatalf("替换后旧 ETag: %d", fresh.Code)
	}
	if _, err = database.Exec(`UPDATE course SET cover_key=NULL,status='unpublished' WHERE course_code='COVER01'`); err != nil {
		t.Fatal(err)
	}
	if got := coverRequest(s, "GET", "/api/v1/courses/COVER01/cover", ""); got.Code != 404 {
		t.Fatalf("下架后图仍可访问: %d", got.Code)
	}
	if got := coverRequest(s, "GET", "/api/v1/course-covers/COVER01/preview", ""); got.Code != 401 || got.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("预览须鉴权且不可缓存: %d", got.Code)
	}
}
func TestCoverNormalizeAndIsolation(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{G: 200, A: 255})
	samples := []struct {
		name, mime string
		encode     func(*bytes.Buffer) error
	}{
		{"a.png", "image/png", func(b *bytes.Buffer) error { return png.Encode(b, img) }},
		{"a.jpeg", "image/jpeg", func(b *bytes.Buffer) error { return jpeg.Encode(b, img, nil) }},
		{"a.webp", "image/webp", func(b *bytes.Buffer) error { return webpencode.Encode(b, img, nil) }},
	}
	for _, sample := range samples {
		t.Run(sample.name, func(t *testing.T) {
			var b bytes.Buffer
			if err := sample.encode(&b); err != nil {
				t.Fatal(err)
			}
			out, ext, status := normalizeCover(b.Bytes(), sample.name, sample.mime)
			if status != 0 || len(out) == 0 {
				t.Fatalf("编码: %d %s", status, ext)
			}
			if _, _, err := image.DecodeConfig(bytes.NewReader(out)); err != nil && ext != "webp" {
				t.Fatal(err)
			}
			if _, _, bad := normalizeCover(b.Bytes(), sample.name, "image/svg+xml"); bad != 415 {
				t.Fatalf("伪造 MIME: %d", bad)
			}
		})
	}
	if _, _, status := normalizeCover(nil, "a.png", "image/png"); status != 422 {
		t.Fatalf("空文件: %d", status)
	}
	if _, _, status := normalizeCover([]byte("script"), "a.png", "image/png"); status != 415 {
		t.Fatalf("签名伪造: %d", status)
	}
	if _, _, status := normalizeCover([]byte("script"), "a.gif", "image/gif"); status != 415 {
		t.Fatalf("GIF: %d", status)
	}
	s, _, root := coverTestServer(t)
	for _, key := range []string{"courses/COVER01/covers/../x.png", "courses/OTHER/covers/0123456789abcdef0123456789abcdef.png", "https://host/cover.png"} {
		if _, e := s.coverFile("COVER01", key); e == nil {
			t.Fatalf("路径或跨课绕过: %s", key)
		}
	}
	dir := filepath.Join(root, "courses", "COVER01")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(dir, "covers")); err == nil {
		if _, e := s.coverFile("COVER01", "courses/COVER01/covers/0123456789abcdef0123456789abcdef.png"); e == nil {
			t.Fatal("符号链接可逃逸")
		}
	}
}
func TestCoverReviewIndexAndSnapshot(t *testing.T) {
	s, database, _ := coverTestServer(t)
	_ = s
	payload, _ := json.Marshal(map[string]any{"review_id": 3, "verdict": "rejected"})
	for i := 0; i < 2; i++ {
		_, err := database.Exec(`INSERT INTO audit_log(actor_type,actor_id,action,target_type,target_id,after) VALUES('staff',1,'course.cover_review','course','COVER01',$1)`, string(payload))
		if (i == 0 && err != nil) || (i == 1 && err == nil) {
			t.Fatalf("结论唯一约束 i=%d: %v", i, err)
		}
	}
	if _, err := database.Exec(`UPDATE course SET cover_key='courses/COVER01/covers/0123456789abcdef0123456789abcdef.png' WHERE course_code='COVER01'`); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := database.QueryRow(`SELECT cover_key FROM course WHERE course_code='COVER01'`).Scan(&got); err != nil || !strings.Contains(got, "COVER01") {
		t.Fatalf("写后登记: %v", err)
	}

}
