package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// 课程封面生命周期：未设置 404 → 管理员上传 → 公开可取 + 列表/详情带 cover_url → 清除后回到 404。
func TestCourseCoverLifecycle(t *testing.T) {
	server, database, _, _ := adminDetailServer(t)
	defer database.Close()
	contentDir := t.TempDir()
	server.cfg.ContentDir = contentDir
	r := server.Router()
	boss := teacherToken(t, r, "boss")

	if got := performJSON(t, r, http.MethodGet, "/api/v1/courses/C1/cover", ""); got.Code != http.StatusNotFound {
		t.Fatalf("未设置封面应 404，实际 %d: %s", got.Code, got.Body.String())
	}
	listBefore := performJSON(t, r, http.MethodGet, "/api/v1/courses", "")
	detailBefore := performJSON(t, r, http.MethodGet, "/api/v1/courses/C1", "")
	if !containsAll(listBefore.Body.String(), `"cover_url":""`) || !containsAll(detailBefore.Body.String(), `"cover_url":""`) {
		t.Fatalf("未设置封面时 cover_url 应为空串：%s | %s", listBefore.Body.String(), detailBefore.Body.String())
	}

	bad := performMultipartWithCookie(t, r, "/api/v1/admin/courses/C1/cover", boss, nil, "note.txt", []byte("not-an-image"))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("非图片应 400，实际 %d: %s", bad.Code, bad.Body.String())
	}

	uploaded := performMultipartWithCookie(t, r, "/api/v1/admin/courses/C1/cover", boss, nil, "封面.PNG", []byte("fake-png-bytes"))
	if uploaded.Code != http.StatusOK || !containsAll(uploaded.Body.String(), `"cover_url":"/api/v1/courses/C1/cover"`) {
		t.Fatalf("封面应上传成功，实际 %d: %s", uploaded.Code, uploaded.Body.String())
	}
	stored := filepath.Join(contentDir, "covers", "C1.png")
	if _, err := os.Stat(stored); err != nil {
		t.Fatalf("封面文件应落盘到 covers/C1.png：%v", err)
	}

	cover := performJSON(t, r, http.MethodGet, "/api/v1/courses/C1/cover", "")
	if cover.Code != http.StatusOK || cover.Body.String() != "fake-png-bytes" {
		t.Fatalf("公开封面应返回原字节，实际 %d %q", cover.Code, cover.Body.String())
	}
	listAfter := performJSON(t, r, http.MethodGet, "/api/v1/courses", "")
	detailAfter := performJSON(t, r, http.MethodGet, "/api/v1/courses/C1", "")
	if !containsAll(listAfter.Body.String(), `"cover_url":"/api/v1/courses/C1/cover"`) || !containsAll(detailAfter.Body.String(), `"cover_url":"/api/v1/courses/C1/cover"`) {
		t.Fatalf("列表与详情都应带 cover_url：%s | %s", listAfter.Body.String(), detailAfter.Body.String())
	}

	if got := performJSONWithBearer(t, r, http.MethodDelete, "/api/v1/admin/courses/C1/cover", "", boss); got.Code != http.StatusOK {
		t.Fatalf("管理员清除封面应 200，实际 %d: %s", got.Code, got.Body.String())
	}
	if got := performJSON(t, r, http.MethodGet, "/api/v1/courses/C1/cover", ""); got.Code != http.StatusNotFound {
		t.Fatalf("清除后应 404，实际 %d", got.Code)
	}
}

// 教师只能给自己「可编辑状态」的课程设封面；已上架课程（published）不允许改。
func TestTeacherCourseCoverRequiresEditable(t *testing.T) {
	server, database, _, _ := adminDetailServer(t)
	defer database.Close()
	contentDir := t.TempDir()
	server.cfg.ContentDir = contentDir
	r := server.Router()
	teacher := teacherToken(t, r, "t1")

	if got := performMultipartWithCookie(t, r, "/api/v1/teacher/courses/C1/cover", teacher, nil, "c.png", []byte("png")); got.Code != http.StatusConflict {
		t.Fatalf("已上架课程改封面应 409，实际 %d: %s", got.Code, got.Body.String())
	}

	if got := performJSONWithBearer(t, r, http.MethodPost, "/api/v1/teacher/courses",
		`{"course_code":"TC-COVER","name":"封面课","line":"main"}`, teacher); got.Code != http.StatusOK {
		t.Fatalf("创建课程失败: %d %s", got.Code, got.Body.String())
	}
	upload := performMultipartWithCookie(t, r, "/api/v1/teacher/courses/TC-COVER/cover", teacher, nil, "cover.webp", []byte("webp-bytes"))
	if upload.Code != http.StatusOK || !containsAll(upload.Body.String(), `"cover_url":"/api/v1/courses/TC-COVER/cover"`) {
		t.Fatalf("教师给自己的可编辑课程设封面应 200，实际 %d: %s", upload.Code, upload.Body.String())
	}
	// 未上架的课程不对外暴露封面（公开接口只认 published 课程详情，但封面路由按课程存在即可取到）。
	if got := performJSON(t, r, http.MethodGet, "/api/v1/courses/TC-COVER/cover", ""); got.Code != http.StatusOK {
		t.Fatalf("封面路由应能取到已上传封面，实际 %d", got.Code)
	}
	if _, err := os.Stat(filepath.Join(contentDir, "covers", "TC-COVER.webp")); err != nil {
		t.Fatalf("教师封面应落盘：%v", err)
	}
}

// 边界：内容目录未配置、空文件、DB 记了 key 但文件丢失，都要给出明确错误而不是 200。
func TestCourseCoverEdgeCases(t *testing.T) {
	server, database, _, _ := adminDetailServer(t)
	defer database.Close()
	r := server.Router()
	boss := teacherToken(t, r, "boss")

	server.cfg.ContentDir = ""
	if got := performMultipartWithCookie(t, r, "/api/v1/admin/courses/C1/cover", boss, nil, "c.png", []byte("png")); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("内容目录未配置应 503，实际 %d: %s", got.Code, got.Body.String())
	}

	server.cfg.ContentDir = t.TempDir()
	if got := performMultipartWithCookie(t, r, "/api/v1/admin/courses/C1/cover", boss, nil, "c.png", []byte{}); got.Code != http.StatusBadRequest {
		t.Fatalf("空文件应 400，实际 %d: %s", got.Code, got.Body.String())
	}

	if _, err := database.Exec(`UPDATE course SET cover_key = 'covers/missing.png' WHERE id = 1`); err != nil {
		t.Fatalf("写入 cover_key 失败: %v", err)
	}
	if got := performJSON(t, r, http.MethodGet, "/api/v1/courses/C1/cover", ""); got.Code != http.StatusNotFound {
		t.Fatalf("封面文件缺失应 404，实际 %d: %s", got.Code, got.Body.String())
	}
}

// 越权与不存在：其他教师的课程、以及不存在的课程都不能设封面。
func TestCourseCoverAuthorization(t *testing.T) {
	server, database, _, _ := adminDetailServer(t)
	defer database.Close()
	server.cfg.ContentDir = t.TempDir()
	r := server.Router()
	ops := teacherToken(t, r, "ops")

	if got := performMultipartWithCookie(t, r, "/api/v1/teacher/courses/C1/cover", ops, nil, "c.png", []byte("png")); got.Code != http.StatusForbidden {
		t.Fatalf("非本人课程应 403，实际 %d: %s", got.Code, got.Body.String())
	}
	if got := performMultipartWithCookie(t, r, "/api/v1/admin/courses/NO-SUCH/cover", ops, nil, "c.png", []byte("png")); got.Code != http.StatusNotFound {
		t.Fatalf("不存在课程应 404，实际 %d: %s", got.Code, got.Body.String())
	}
	if got := performJSON(t, r, http.MethodGet, "/api/v1/courses/NO-SUCH/cover", ""); got.Code != http.StatusNotFound {
		t.Fatalf("不存在课程的封面应 404，实际 %d", got.Code)
	}
}

// 删除链路与剩余守卫：教师删自己课程的封面、删已上架课程被拒、管理员删不存在课程、
// 内容目录未配置时公开读取退避、以及 cover_key 越出内容目录时拒绝。
func TestCourseCoverDeleteAndGuards(t *testing.T) {
	server, database, _, _ := adminDetailServer(t)
	defer database.Close()
	contentDir := t.TempDir()
	server.cfg.ContentDir = contentDir
	r := server.Router()
	boss := teacherToken(t, r, "boss")
	teacher := teacherToken(t, r, "t1")

	// 1) 教师删除自己课程（草稿可编辑）的封面。
	if got := performJSONWithBearer(t, r, http.MethodPost, "/api/v1/teacher/courses",
		`{"course_code":"TC-DEL","name":"删封面课","line":"main"}`, teacher); got.Code != http.StatusOK {
		t.Fatalf("创建课程失败: %d %s", got.Code, got.Body.String())
	}
	if got := performMultipartWithCookie(t, r, "/api/v1/teacher/courses/TC-DEL/cover", teacher, nil, "c.jpg", []byte("jpg-bytes")); got.Code != http.StatusOK {
		t.Fatalf("上传封面应 200，实际 %d: %s", got.Code, got.Body.String())
	}
	if got := performJSONWithBearer(t, r, http.MethodDelete, "/api/v1/teacher/courses/TC-DEL/cover", "", teacher); got.Code != http.StatusOK {
		t.Fatalf("教师删除自己课程封面应 200，实际 %d: %s", got.Code, got.Body.String())
	}
	if got := performJSON(t, r, http.MethodGet, "/api/v1/courses/TC-DEL/cover", ""); got.Code != http.StatusNotFound {
		t.Fatalf("删除后公开封面应 404，实际 %d", got.Code)
	}
	// 文件仍保留在内容目录，便于回滚（只清 cover_key）。
	if _, err := os.Stat(filepath.Join(contentDir, "covers", "TC-DEL.jpg")); err != nil {
		t.Fatalf("删除封面不应删除落盘文件：%v", err)
	}

	// 2) 已上架课程不可由教师删除封面；管理员可以。
	if got := performJSONWithBearer(t, r, http.MethodDelete, "/api/v1/teacher/courses/C1/cover", "", teacher); got.Code != http.StatusConflict {
		t.Fatalf("已上架课程教师删封面应 409，实际 %d: %s", got.Code, got.Body.String())
	}
	if got := performJSONWithBearer(t, r, http.MethodDelete, "/api/v1/admin/courses/C1/cover", "", boss); got.Code != http.StatusOK {
		t.Fatalf("管理员删已上架课程封面应 200，实际 %d: %s", got.Code, got.Body.String())
	}

	// 3) 管理员删不存在的课程。
	if got := performJSONWithBearer(t, r, http.MethodDelete, "/api/v1/admin/courses/NO-SUCH/cover", "", boss); got.Code != http.StatusNotFound {
		t.Fatalf("管理员删不存在课程封面应 404，实际 %d: %s", got.Code, got.Body.String())
	}

	// 4) 内容目录未配置时公开封面退避为 503（而不是 404 或空 200）。
	server.cfg.ContentDir = ""
	if got := performJSON(t, r, http.MethodGet, "/api/v1/courses/C1/cover", ""); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("内容目录未配置应 503，实际 %d: %s", got.Code, got.Body.String())
	}

	// 5) cover_key 指向内容目录之外时拒绝，避免任意文件读取。
	server.cfg.ContentDir = contentDir
	if _, err := database.Exec(`UPDATE course SET cover_key = '../escape.png' WHERE id = 1`); err != nil {
		t.Fatalf("写入越界 cover_key 失败: %v", err)
	}
	if got := performJSON(t, r, http.MethodGet, "/api/v1/courses/C1/cover", ""); got.Code != http.StatusForbidden {
		t.Fatalf("越界 cover_key 应 403，实际 %d: %s", got.Code, got.Body.String())
	}
}

// 「我的课程」也要带封面，否则学员端列表与课程广场视觉不一致。
func TestMyCoursesCarriesCoverURL(t *testing.T) {
	server, database, _, _ := adminDetailServer(t)
	defer database.Close()
	server.cfg.ContentDir = t.TempDir()
	r := server.Router()
	boss := teacherToken(t, r, "boss")

	if got := performMultipartWithCookie(t, r, "/api/v1/admin/courses/C1/cover", boss, nil, "c.png", []byte("png")); got.Code != http.StatusOK {
		t.Fatalf("上传封面失败: %d %s", got.Code, got.Body.String())
	}
	student := extractJSONField(t, performJSON(t, r, http.MethodPost, "/api/v1/auth/login",
		`{"phone":"13812345678","password":"password-1"}`).Body.String(), "token")
	got := performJSONWithCookie(t, r, http.MethodGet, "/api/v1/me/courses", "", student)
	if got.Code != http.StatusOK || !containsAll(got.Body.String(), `"cover_url":"/api/v1/courses/C1/cover"`) {
		t.Fatalf("我的课程应带 cover_url，实际 %d: %s", got.Code, got.Body.String())
	}
}
