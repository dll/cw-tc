package course

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var ErrCertConfigRequired = errors.New("platform 课上架前必填证书名与合格线")

// ErrCoverReviewRequired 重新上架前，当前封面须先通过营销素材合规复核（course.cover_review 且 verdict=approved）。
var ErrCoverReviewRequired = errors.New("重新上架前须完成封面素材合规复核")

// ReviewCourse 管理员审核：submitted → approved/rejected，六维打分落 course_review + 更新课程状态。
func ReviewCourse(ctx context.Context, db *sql.DB, in ReviewInput) error {
	if db == nil || in.CourseCode == "" || in.ReviewerID <= 0 {
		return ErrCourseInput
	}
	var status string
	var contentVersion int
	if err := db.QueryRowContext(ctx,
		`SELECT status, content_version FROM course WHERE course_code = $1`, in.CourseCode).Scan(&status, &contentVersion); err != nil {
		if err == sql.ErrNoRows {
			return ErrCourseNotFound
		}
		return err
	}
	if status != "submitted" {
		return ErrInvalidTransition
	}
	// 审核绑定课程当前内容版本（不信任客户端传入的版本号）。
	in.ContentVersion = contentVersion
	if _, err := SubmitReview(ctx, db, in); err != nil {
		return err
	}
	rejectReason := ""
	if in.Verdict == "rejected" {
		rejectReason = in.IssueList
	}
	now := time.Now().UTC().Format(time.RFC3339)
	total := in.ScoreMaterial + in.ScoreObjective + in.ScoreCase + in.ScoreLessonPlan + in.ScoreSlides + in.ScoreLab
	_, err := db.ExecContext(ctx,
		`UPDATE course SET status=$1, reviewed_at=$2, reviewed_by=$3, reject_reason=$4, quality_score=$5 WHERE course_code=$6`,
		in.Verdict, now, in.ReviewerID, rejectReason, total, in.CourseCode)
	return err
}

// PublishCourse 管理员上架/重新上架：approved 或 unpublished → published。
// 上架前三项配置必须齐备：专业（本函数校验）、价格（默认值可改）、证书配置（platform 必填）。
func PublishCourse(ctx context.Context, db *sql.DB, courseCode string, adminID int64) error {
	if db == nil || courseCode == "" || adminID <= 0 {
		return ErrCourseInput
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status, source string
	var certNames, certLines sql.NullString
	var majorID sql.NullInt64
	var coverKey sql.NullString
	var contentVersion int
	if err := tx.QueryRowContext(ctx,
		`SELECT status, source, cert_names, cert_pass_lines, major_id, cover_key, content_version FROM course WHERE course_code = $1`, courseCode).
		Scan(&status, &source, &certNames, &certLines, &majorID, &coverKey, &contentVersion); err != nil {
		if err == sql.ErrNoRows {
			return ErrCourseNotFound
		}
		return err
	}
	// approved → published（首次上架）；unpublished → published（重新上架）
	if status != "approved" && status != "unpublished" {
		return ErrInvalidTransition
	}
	if !majorID.Valid {
		return ErrMajorRequired
	}
	// platform 课上架前必填（上游课已有冻结值）
	if source == "platform" && (!certNames.Valid || certNames.String == "" || !certLines.Valid || certLines.String == "") {
		return ErrCertConfigRequired
	}
	// 重新上架（unpublished → published）前，当前封面须已通过素材合规复核并留痕。
	// 封面是营销素材：图片文件存在不代表已审核；首发无封面不受影响，首发有封面按 PM §5「封面不是上架前置」放行。
	if status == "unpublished" && coverKey.Valid && coverKey.String != "" {
		ok, err := coverReviewApproved(ctx, tx, courseCode, coverKey.String)
		if err != nil {
			return err
		}
		if !ok {
			return ErrCoverReviewRequired
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`UPDATE course SET status='published', published_version=content_version, updated_at=$1 WHERE course_code=$2`,
		now, courseCode); err != nil {
		return err
	}
	// 每次发布追加改版记录（revision_no 递增，历史不可覆盖）。
	var revisionNo int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(revision_no),0)+1 FROM course_revision WHERE course_code = $1`, courseCode).
		Scan(&revisionNo); err != nil {
		return err
	}
	digest := fmt.Sprintf("从 %s 上架到 published（内容版本 v%d）", status, contentVersion)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO course_revision(course_code, revision_no, content_version, changed_digest, published_at) VALUES($1,$2,$3,$4,$5)`,
		courseCode, revisionNo, contentVersion, digest, now); err != nil {
		return err
	}
	return tx.Commit()
}

// UnpublishCourse 管理员下架：published → unpublished。
// 已购学员的权益与证书不受影响（仍可学可测），不在此处撤销。
func UnpublishCourse(ctx context.Context, db *sql.DB, courseCode string, adminID int64) error {
	if db == nil || courseCode == "" || adminID <= 0 {
		return ErrCourseInput
	}
	var status string
	if err := db.QueryRowContext(ctx,
		`SELECT status FROM course WHERE course_code = $1`, courseCode).Scan(&status); err != nil {
		if err == sql.ErrNoRows {
			return ErrCourseNotFound
		}
		return err
	}
	if status != "published" {
		return ErrInvalidTransition
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE course SET status='unpublished', updated_at=$1 WHERE course_code=$2`, now, courseCode); err != nil {
		return err
	}
	// 下架即移除关联运营位，避免首页/广场留死链（PRD §7.10.12）。
	if _, err := tx.ExecContext(ctx,
		`UPDATE operation_slot SET status='removed' WHERE course_code=$1 AND status IN ('draft','active')`, courseCode); err != nil {
		return err
	}
	return tx.Commit()
}

// coverReviewApproved 判断课程当前封面是否存在已通过的素材合规复核记录。
// 判定口径：audit_log 中存在 action='course.cover_review'、target_id=课程码、
// after.verdict='approved' 且 after.key 等于当前 cover_key 的记录（图片文件存在本身不视为审核通过）。
// 在 Go 侧解析 after JSON，避免依赖 PG/SQLite 两套方言的 JSON 提取差异。
func coverReviewApproved(ctx context.Context, tx *sql.Tx, courseCode, coverKey string) (bool, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT after FROM audit_log WHERE action='course.cover_review' AND target_id=$1`, courseCode)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		var rec struct {
			Verdict string  `json:"verdict"`
			Key     *string `json:"key"`
		}
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			continue // 历史记录格式不符则跳过，不阻断。
		}
		if rec.Verdict == "approved" && rec.Key != nil && *rec.Key == coverKey {
			return true, nil
		}
	}
	return false, rows.Err()
}
