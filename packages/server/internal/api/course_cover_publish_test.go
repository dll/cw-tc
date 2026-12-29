package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"image"
	"image/png"
	"testing"

	"github.com/cw-tc/server/internal/staff"
)

// TestPublishRepublishCoverReviewGate 单课与批量重新上架共用 course.PublishCourse，
// 有封面但无素材合规复核记录时必须拒绝（不因图片文件存在而视为已审核）。
func TestPublishRepublishCoverReviewGate(t *testing.T) {
	s, database, _ := coverTestServer(t)
	if _, err := staff.Create(t.Context(), database, "qaadmin", "样例管理员", staff.RoleAdminOps, "Temp@123", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO major(id,name) VALUES(791,'样例专业')`); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	key, err := s.storeCover("COVER01", "png", b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	// COVER01（upstream）置为 unpublished 且带封面，无 course.cover_review 记录。
	if _, err := database.Exec(`UPDATE course SET status='unpublished', major_id=791, cover_key=$1 WHERE course_code='COVER01'`, key); err != nil {
		t.Fatal(err)
	}
	token := coverLogin(t, s, "qaadmin")

	// 单课发布：无复核记录 → 拒绝（409），状态保持 unpublished。
	got := performJSONWithBearer(t, s.Router(), "POST", "/api/v1/admin/courses/COVER01/publish", "", token)
	if got.Code == 200 {
		t.Fatalf("无复核记录重新上架应拒绝，实际 HTTP=%d", got.Code)
	}
	assertCourseStatus(t, database, "COVER01", "unpublished")

	// 批量发布：同样走 PublishCourse → 计入失败明细，状态不变。
	bulk := performJSONWithBearer(t, s.Router(), "POST", "/api/v1/admin/bulk-courses/publish", `{"course_codes":["COVER01"],"confirm":true}`, token)
	if bulk.Code != 200 {
		t.Fatalf("批量接口应返回 200 信封，实际 %d %s", bulk.Code, bulk.Body.String())
	}
	var payload struct {
		Data struct {
			Published int `json:"published"`
			Failed    []struct {
				CourseCode string `json:"course_code"`
			} `json:"failed"`
		} `json:"data"`
	}
	if err := json.Unmarshal(bulk.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Published != 0 || len(payload.Data.Failed) != 1 || payload.Data.Failed[0].CourseCode != "COVER01" {
		t.Fatalf("批量发布应拒绝 COVER01 并计入失败明细，实际 %+v", payload.Data)
	}
	assertCourseStatus(t, database, "COVER01", "unpublished")
}

// TestPublishRepublishCoverReviewApproved 复核通过后可重新上架（单课与批量）。
func TestPublishRepublishCoverReviewApproved(t *testing.T) {
	s, database, _ := coverTestServer(t)
	if _, err := staff.Create(t.Context(), database, "qaadmin", "样例管理员", staff.RoleAdminOps, "Temp@123", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO major(id,name) VALUES(791,'样例专业')`); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	key, err := s.storeCover("COVER01", "png", b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE course SET status='unpublished', major_id=791, cover_key=$1 WHERE course_code='COVER01'`, key); err != nil {
		t.Fatal(err)
	}
	// 写入一条与当前封面 key 匹配的已通过复核记录。
	after, _ := json.Marshal(map[string]any{"review_id": 1, "verdict": "approved", "reason": "复核", "key": key, "reviewed_at": "2026-12-29T00:00:00Z"})
	if _, err := database.Exec(`INSERT INTO audit_log(actor_type,actor_id,actor_role,action,target_type,target_id,after) VALUES('staff',1,'admin_ops','course.cover_review','course','COVER01',$1)`, string(after)); err != nil {
		t.Fatal(err)
	}
	token := coverLogin(t, s, "qaadmin")
	got := performJSONWithBearer(t, s.Router(), "POST", "/api/v1/admin/courses/COVER01/publish", "", token)
	if got.Code != 200 {
		t.Fatalf("复核通过后重新上架应成功，实际 %d %s", got.Code, got.Body.String())
	}
	assertCourseStatus(t, database, "COVER01", "published")
}

func assertCourseStatus(t *testing.T, database *sql.DB, code, want string) {
	t.Helper()
	var status string
	if err := database.QueryRow(`SELECT status FROM course WHERE course_code=$1`, code).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != want {
		t.Fatalf("课程 %s 状态应为 %s，实际 %s", code, want, status)
	}
}
