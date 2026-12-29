package course

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

// publishReadyCourse 构造一门已审核通过（approved）且证书配置齐备的 platform 课，返回课程码。
func publishReadyCourse(t *testing.T, database *sql.DB) string {
	t.Helper()
	ctx := context.Background()
	code, err := CreatePlatformCourse(ctx, database, CreateCourseInput{TeacherID: 1, Name: "封面课", Line: "main", MajorID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := SubmitCourse(ctx, database, code, 1); err != nil {
		t.Fatal(err)
	}
	if err := ReviewCourse(ctx, database, ReviewInput{CourseCode: code, ContentVersion: 1, ReviewerID: 1, ReviewerRole: "admin_ops", ScoreMaterial: 25, ScoreObjective: 15, ScoreCase: 15, ScoreLessonPlan: 15, ScoreSlides: 15, ScoreLab: 15, Verdict: "approved"}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE course SET cert_names='{"L1":"初级"}', cert_pass_lines='{"L1":60}' WHERE course_code=$1`, code); err != nil {
		t.Fatal(err)
	}
	return code
}

// insertCoverReview 写入一条 course.cover_review 审计结论（与 adminCoverReview 的 after 结构一致）。
func insertCoverReview(t *testing.T, database *sql.DB, code, coverKey, verdict string, reviewID int) {
	t.Helper()
	after := fmt.Sprintf(`{"review_id":%d,"verdict":%q,"reason":"复核","key":%q,"reviewed_at":"2026-12-29T00:00:00Z"}`, reviewID, verdict, coverKey)
	if _, err := database.Exec(`INSERT INTO audit_log(actor_type,actor_id,actor_role,action,target_type,target_id,after) VALUES('staff',1,'admin_ops','course.cover_review','course',$1,$2)`, code, after); err != nil {
		t.Fatal(err)
	}
}

// TestPublishCourseRequiresCoverReviewOnRepublish 重新上架（unpublished → published）前，
// 当前封面须有 course.cover_review（verdict=approved 且 key 匹配）；无/驳回/不匹配均拒绝。
func TestPublishCourseRequiresCoverReviewOnRepublish(t *testing.T) {
	database := courseDB(t)
	defer database.Close()
	ctx := context.Background()

	code := publishReadyCourse(t, database)
	coverKey := "courses/" + code + "/covers/0123456789abcdef0123456789abcdef.png"
	if _, err := database.Exec(`UPDATE course SET status='unpublished', cover_key=$1 WHERE course_code=$2`, coverKey, code); err != nil {
		t.Fatal(err)
	}

	// 有封面、无复核记录 → 拒绝。
	if err := PublishCourse(ctx, database, code, 1); err != ErrCoverReviewRequired {
		t.Fatalf("无复核记录重新上架应报 ErrCoverReviewRequired，实际 %v", err)
	}

	// 被驳回的复核不算通过 → 仍拒绝。
	insertCoverReview(t, database, code, coverKey, "rejected", 1)
	if err := PublishCourse(ctx, database, code, 1); err != ErrCoverReviewRequired {
		t.Fatalf("驳回复核后重新上架仍应拒绝，实际 %v", err)
	}

	// 复核通过且 key 匹配当前封面 → 放行。
	insertCoverReview(t, database, code, coverKey, "approved", 2)
	if err := PublishCourse(ctx, database, code, 1); err != nil {
		t.Fatalf("复核通过后重新上架应成功，实际 %v", err)
	}
	var status string
	_ = database.QueryRow(`SELECT status FROM course WHERE course_code=$1`, code).Scan(&status)
	if status != "published" {
		t.Fatalf("重新上架后应为 published，实际 %s", status)
	}
}

// TestPublishCourseCoverGateEdgeCases 空封面重新上架、首发有封面、复核 key 与当前封面不符等边界。
func TestPublishCourseCoverGateEdgeCases(t *testing.T) {
	database := courseDB(t)
	defer database.Close()
	ctx := context.Background()

	// 无封面重新上架 → 放行（封面非上架前置）。
	code1 := publishReadyCourse(t, database)
	if _, err := database.Exec(`UPDATE course SET status='unpublished' WHERE course_code=$1`, code1); err != nil {
		t.Fatal(err)
	}
	if err := PublishCourse(ctx, database, code1, 1); err != nil {
		t.Fatalf("无封面重新上架应成功，实际 %v", err)
	}

	// 首发有封面（approved，无复核记录）→ 放行。
	code2 := publishReadyCourse(t, database)
	coverKey2 := "courses/" + code2 + "/covers/0123456789abcdef0123456789abcdef.png"
	if _, err := database.Exec(`UPDATE course SET cover_key=$1 WHERE course_code=$2`, coverKey2, code2); err != nil {
		t.Fatal(err)
	}
	if err := PublishCourse(ctx, database, code2, 1); err != nil {
		t.Fatalf("首发有封面应放行（封面非首发上架前置），实际 %v", err)
	}

	// 复核通过的 key 与当前封面不匹配 → 拒绝。
	code3 := publishReadyCourse(t, database)
	current := "courses/" + code3 + "/covers/0123456789abcdef0123456789abcdef.png"
	other := "courses/" + code3 + "/covers/ffffffffffffffffffffffffffffffff.png"
	if _, err := database.Exec(`UPDATE course SET status='unpublished', cover_key=$1 WHERE course_code=$2`, current, code3); err != nil {
		t.Fatal(err)
	}
	insertCoverReview(t, database, code3, other, "approved", 3)
	if err := PublishCourse(ctx, database, code3, 1); err != ErrCoverReviewRequired {
		t.Fatalf("复核通过的 key 与当前封面不符应拒绝，实际 %v", err)
	}
}
