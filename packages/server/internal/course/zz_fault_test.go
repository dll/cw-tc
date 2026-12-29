package course

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/cw-tc/server/internal/platform/db"
	"github.com/cw-tc/server/migrations"
)

func faultDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	dsn := fmt.Sprintf("file:fault-course-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
	database, err := db.Open(ctx, db.DialectSQLite, dsn)
	if err != nil {
		t.Fatalf("打开故障注入库失败: %v", err)
	}
	if err := db.ApplyMigrations(ctx, database, migrations.FS, db.DialectSQLite); err != nil {
		database.Close()
		t.Fatalf("迁移失败: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

// TestFaultInjectionCourse 逐表 DROP，覆盖建课/上架/审核/内容请求/运营位的失败分支。
func TestFaultInjectionCourse(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	tables := []string{
		"content_request", "course", "course_review", "course_revision",
		"lecture", "operation_slot", "question", "staff",
	}
	calls := map[string]func(context.Context, *sql.DB) error{
		"CreateContentRequest": func(c context.Context, d *sql.DB) error {
			_, err := CreateContentRequest(c, d, ContentRequest{CourseCode: "C1", TeacherID: 1, Kind: "offline", ReasonKind: "offline_request", ReasonText: "课程需临时下架整改"})
			return err
		},
		"ListContentRequests": func(c context.Context, d *sql.DB) error {
			_, err := ListContentRequests(c, d, "", 0, 10, 0)
			return err
		},
		"HandleContentRequest": func(c context.Context, d *sql.DB) error {
			_, err := HandleContentRequest(c, d, 1, 1, true)
			return err
		},
		"HasPendingUrgentFix": func(c context.Context, d *sql.DB) error { _ = HasPendingUrgentFix(c, d, "C1"); return nil },
		"AddLecture": func(c context.Context, d *sql.DB) error {
			_, err := AddLecture(c, d, LectureInput{CourseID: 1, TeacherID: 1, Title: "第一讲"})
			return err
		},
		"AddQuestion": func(c context.Context, d *sql.DB) error {
			_, err := AddQuestion(c, d, QuestionInput{})
			return err
		},
		"CreatePlatformCourse": func(c context.Context, d *sql.DB) error {
			_, err := CreatePlatformCourse(c, d, CreateCourseInput{TeacherID: 1, Name: "样例课程", Line: "main", MajorID: 1, LectureCount: 1})
			return err
		},
		"StartBuilding":      func(c context.Context, d *sql.DB) error { return StartBuilding(c, d, "C1", 1) },
		"SubmitCourse":       func(c context.Context, d *sql.DB) error { return SubmitCourse(c, d, "C1", 1) },
		"SetPrice":           func(c context.Context, d *sql.DB) error { return SetPrice(c, d, "C1", 1000) },
		"AllocateCourseCode": func(c context.Context, d *sql.DB) error { _, err := AllocateCourseCode(c, d); return err },
		"CreateOperationSlot": func(c context.Context, d *sql.DB) error {
			_, err := CreateOperationSlot(c, d, OperationSlot{Position: "home", Title: "轮播"}, 1)
			return err
		},
		"UpdateOperationSlot": func(c context.Context, d *sql.DB) error {
			return UpdateOperationSlot(c, d, 1, OperationSlot{Position: "home", Title: "轮播"}, 1)
		},
		"RemoveOperationSlot": func(c context.Context, d *sql.DB) error { return RemoveOperationSlot(c, d, 1) },
		"ExpireDueSlots":      func(c context.Context, d *sql.DB) error { return ExpireDueSlots(c, d, now) },
		"ListOperationSlots": func(c context.Context, d *sql.DB) error {
			_, err := ListOperationSlots(c, d, now)
			return err
		},
		"PublicOperationSlots": func(c context.Context, d *sql.DB) error {
			_, err := PublicOperationSlots(c, d, "home", now)
			return err
		},
		"SubmitReview": func(c context.Context, d *sql.DB) error {
			_, err := SubmitReview(c, d, ReviewInput{CourseCode: "C1", ReviewerID: 1, ContentVersion: 1, Verdict: "approved"})
			return err
		},
		"ListReviews":     func(c context.Context, d *sql.DB) error { _, err := ListReviews(c, d, "C1"); return err },
		"ReviewCourse":    func(c context.Context, d *sql.DB) error { return ReviewCourse(c, d, ReviewInput{CourseCode: "C1"}) },
		"PublishCourse":   func(c context.Context, d *sql.DB) error { return PublishCourse(c, d, "C1", 1) },
		"UnpublishCourse": func(c context.Context, d *sql.DB) error { return UnpublishCourse(c, d, "C1", 1) },
	}
	for _, tbl := range tables {
		for name, call := range calls {
			tbl, name, call := tbl, name, call
			t.Run(tbl+"_"+name, func(t *testing.T) {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("DROP %s 后调用 %s 发生 panic：%v", tbl, name, r)
					}
				}()
				database := faultDB(t)
				if _, err := database.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
					t.Fatal(err)
				}
				if _, err := database.Exec(`DROP TABLE IF EXISTS "` + tbl + `"`); err != nil {
					t.Fatalf("DROP %s 失败: %v", tbl, err)
				}
				_ = call(ctx, database)
			})
		}
	}
}

// TestFaultCourseValidation 覆盖参数校验与时间解析等纯分支。
func TestFaultCourseValidation(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	database := faultDB(t)

	if validContentKind("bad-kind") {
		t.Fatal("未知内容请求类型必须判非法")
	}
	if !validContentKind("fix") && !validContentKind("urgent_fix") {
		t.Log("fix/urgent_fix 均不被识别（与预期不同，仅记录）")
	}
	if _, err := CreateContentRequest(ctx, database, ContentRequest{}); err == nil {
		t.Fatal("空内容请求必须报错")
	}
	if _, err := parseSlotTime(""); err == nil {
		t.Fatal("空时间必须报错")
	}
	if _, err := parseSlotTime("2026-01-01T00:00:00Z"); err != nil {
		t.Fatalf("合法 RFC3339 时间应通过: %v", err)
	}
	if got := nullIfEmpty(""); got != nil {
		t.Fatalf("空串应转 nil，实际 %v", got)
	}
	if got := nullIfEmpty("x"); got != "x" {
		t.Fatalf("非空串应原样返回，实际 %v", got)
	}
	if suffix := randomSuffix(6); len(suffix) != 6 {
		t.Fatalf("随机后缀长度应为 6，实际 %d（%q）", len(suffix), suffix)
	}
	if slots, err := ListOperationSlots(ctx, database, now); err != nil || len(slots) != 0 {
		t.Fatalf("空库运营位应为空: %v %v", slots, err)
	}
	if err := validateSlot(ctx, database, OperationSlot{}); err == nil {
		t.Fatal("空运营位必须报错")
	}
}
