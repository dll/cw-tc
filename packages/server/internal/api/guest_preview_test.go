package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/cw-tc/server/internal/resource"
)

// 试学（is_preview / free_preview_lectures）讲次的资源清单必须对游客开放：
// 学生端「试学」按钮不要求登录，未登录时前端会直接拿资源清单去播。
func TestPreviewLectureResourcesAllowsGuest(t *testing.T) {
	router, cfg, _ := newResourceServer(t, true, "slides", "lesson/page.pdf", false)
	resp := performJSON(t, router, http.MethodGet, "/api/v1/courses/AI-01/lectures/1/resources", "")
	if resp.Code != http.StatusOK {
		t.Fatalf("未登录访问试学讲次资源应 200，实际 %d: %s", resp.Code, resp.Body.String())
	}
	var body struct {
		Data struct {
			Items []struct {
				StorageKey string `json:"storage_key"`
				ExpiresAt  int64  `json:"expires_at"`
				Signature  string `json:"signature"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil || len(body.Data.Items) == 0 {
		t.Fatalf("游客资源清单解析失败: %v %s", err, resp.Body.String())
	}
	item := body.Data.Items[0]
	if !resource.Verify([]byte(cfg.SessionSecret), item.StorageKey, time.Unix(item.ExpiresAt, 0), item.Signature) {
		t.Fatal("游客签名应可被服务端验证（签名锚点为 student=0）")
	}
}

// 游客拿到的媒体 URL 必须真的能取到字节流（Range 分段），否则前端播放器仍然黑屏。
func TestGuestSignedMediaStreams(t *testing.T) {
	key := "course/video/guest-sample.mp4"
	router, cfg, _ := newResourceServer(t, true, "video", key, false)
	cfg.MediaForceFile = true
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "course", "video"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(key)), []byte("guest-video-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.ContentDir = dir

	listed := performJSON(t, router, http.MethodGet, "/api/v1/courses/AI-01/lectures/1/resources", "")
	if listed.Code != http.StatusOK {
		t.Fatalf("游客试学资源清单应 200: %d %s", listed.Code, listed.Body.String())
	}
	var body struct {
		Data struct {
			Items []struct {
				URL string `json:"url"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &body); err != nil || len(body.Data.Items) != 1 || body.Data.Items[0].URL == "" {
		t.Fatalf("游客应拿到视频 URL: %v %s", err, listed.Body.String())
	}
	if !containsAll(body.Data.Items[0].URL, "student=0") && !containsAll(body.Data.Items[0].URL, "student%3D0") {
		t.Fatalf("游客媒体 URL 应以 student=0 签名，实际 %q", body.Data.Items[0].URL)
	}
	req := httptest.NewRequest(http.MethodGet, body.Data.Items[0].URL, nil)
	req.Header.Set("Range", "bytes=0-5")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "guest-" {
		t.Fatalf("游客 Range 请求应 206+前 6 字节，实际 %d %q", rec.Code, rec.Body.String())
	}
}

// 游客签名只对试学讲次有效：拿同一套签名规则去换付费讲次的资源必须 403。
func TestGuestMediaDeniedForPaidLecture(t *testing.T) {
	key := "course/video/paid-sample.mp4"
	router, cfg, _ := newResourceServer(t, false, "video", key, false)
	cfg.MediaForceFile = true
	cfg.ContentDir = t.TempDir()

	expires := time.Now().Add(time.Hour)
	sig := resource.Sign([]byte(cfg.SessionSecret), "media:0:"+key, expires)
	query := url.Values{}
	query.Set("key", key)
	query.Set("expires", strconv.FormatInt(expires.Unix(), 10))
	query.Set("student", "0")
	query.Set("sig", sig)
	resp := performJSON(t, router, http.MethodGet, "/api/v1/assets/media?"+query.Encode(), "")
	if resp.Code != http.StatusForbidden {
		t.Fatalf("游客访问付费讲次视频应 403，实际 %d: %s", resp.Code, resp.Body.String())
	}
}

// 下架/草稿课程的试学不再对外提供：游客必须被拒，不能拿旧链接继续看。
func TestGuestPreviewDeniedWhenCourseNotPublished(t *testing.T) {
	router, _, _, database := newResourceServerWithDB(t, true, "slides", "lesson/page.pdf", false)
	defer database.Close()
	if _, err := database.Exec(`UPDATE course SET status = 'unpublished' WHERE id = 1`); err != nil {
		t.Fatalf("改课程状态失败: %v", err)
	}
	resp := performJSON(t, router, http.MethodGet, "/api/v1/courses/AI-01/lectures/1/resources", "")
	if resp.Code != http.StatusForbidden {
		t.Fatalf("非上架课程的试学应 403，实际 %d: %s", resp.Code, resp.Body.String())
	}
}

// 游客在试学讲次上的 HTML 讲义及其同目录依赖同样可用（否则 HTML 课件打不开）。
func TestGuestInlineAssetForPreviewLecture(t *testing.T) {
	router, cfg, _, database := newResourceServerWithDB(t, true, "html", "lesson/page.html", false)
	defer database.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "lesson", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lesson", "page.html"), []byte("<html>guest</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lesson", "assets", "cover.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.ContentDir = dir
	cfg.MediaForceFile = true

	listed := performJSON(t, router, http.MethodGet, "/api/v1/courses/AI-01/lectures/1/resources", "")
	if listed.Code != http.StatusOK {
		t.Fatalf("游客试学 HTML 清单应 200: %d %s", listed.Code, listed.Body.String())
	}
	var body struct {
		Data struct {
			Items []struct {
				Kind          string `json:"kind"`
				InlineBaseURL string `json:"inline_base_url"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &body); err != nil || len(body.Data.Items) == 0 {
		t.Fatalf("解析失败: %v %s", err, listed.Body.String())
	}
	base := body.Data.Items[0].InlineBaseURL
	if base == "" || !containsAll(base, "/api/v1/assets/inline/0/") {
		t.Fatalf("游客 HTML 基址应以 student=0 生成，实际 %q", base)
	}
	if got := performJSON(t, router, http.MethodGet, base+"assets/cover.png", ""); got.Code != http.StatusOK {
		t.Fatalf("游客取 HTML 同目录依赖应 200，实际 %d: %s", got.Code, got.Body.String())
	}
}
