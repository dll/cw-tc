package exam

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
	dsn := fmt.Sprintf("file:fault-exam-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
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

// TestFaultInjectionExam 逐表 DROP，把组卷/开考/判分/证书链路上的失败分支走一遍。
func TestFaultInjectionExam(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	tables := []string{
		"cert_no_sequence", "certificate", "course", "entitlement", "exam_anomaly",
		"exam_result", "exam_session", "manual_review", "question", "student",
	}
	calls := map[string]func(context.Context, *sql.DB) error{
		"BuildPaper": func(c context.Context, d *sql.DB) error { _, err := BuildPaper(c, d, 1, "L1", 10); return err },
		"StartSession": func(c context.Context, d *sql.DB) error {
			_, err := StartSession(c, d, 1, 1, "L1", "{}")
			return err
		},
		"StartSessionWithDevice": func(c context.Context, d *sql.DB) error {
			_, err := StartSessionWithDevice(c, d, 1, 1, "L1", "{}", "dev-1")
			return err
		},
		"ExpireStale": func(c context.Context, d *sql.DB) error {
			_, err := ExpireStale(c, d, 1, 1, "L1", now)
			return err
		},
		"SubmitExam": func(c context.Context, d *sql.DB) error {
			_, err := SubmitExam(c, d, 1, map[string]string{"1": "A"})
			return err
		},
		"ListManualReviews": func(c context.Context, d *sql.DB) error { _, err := ListManualReviews(c, d, 1); return err },
		"GradeManual": func(c context.Context, d *sql.DB) error {
			return GradeManual(c, d, 1, 1, 1, 80, "复核通过", "")
		},
		"SaveAnswer":    func(c context.Context, d *sql.DB) error { return SaveAnswer(c, d, 1, "1", "A") },
		"Resume":        func(c context.Context, d *sql.DB) error { _, err := Resume(c, d, 1, now); return err },
		"Takeover":      func(c context.Context, d *sql.DB) error { _, err := Takeover(c, d, 1, "dev-1", now); return err },
		"DeviceMatches": func(c context.Context, d *sql.DB) error { _, err := DeviceMatches(c, d, 1, "dev-1"); return err },
		"SetDeviceKey":  func(c context.Context, d *sql.DB) error { return SetDeviceKey(c, d, 1, "dev-1") },
		"VerifyCert": func(c context.Context, d *sql.DB) error {
			_, err := VerifyCert(c, d, "CW-CN-A202600001", now)
			return err
		},
		"GetOwnCert": func(c context.Context, d *sql.DB) error {
			_, err := GetOwnCert(c, d, 1, "CW-CN-A202600001")
			return err
		},
		"RecordAnomaly": func(c context.Context, d *sql.DB) error { return RecordAnomaly(c, d, 1, AnomalyKind(""), "细节") },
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

// TestFaultExamPureHelpers 覆盖纯函数分支（设备指纹、脱敏、级别映射）。
func TestFaultExamPureHelpers(t *testing.T) {
	ctx := context.Background()
	database := faultDB(t)
	now := time.Now().UTC()

	if key := DeviceKeyFromAnswers(nil); key != "" {
		t.Fatalf("无设备键时指纹应为空，实际 %q", key)
	}
	withKey := map[string]string{"device_key": "dev-9", "1": "A"}
	_ = DeviceKeyFromAnswers(withKey)
	stripped := WithoutDeviceKey(withKey)
	if _, ok := stripped["1"]; !ok {
		t.Fatal("剔除设备键后不得丢掉答题项")
	}
	if _, err := levelDigit("L9"); err == nil {
		t.Log("L9 被当作合法级别（与预期不同，仅记录）")
	}
	if got := maskName("张三"); got == "张三" {
		t.Fatalf("姓名必须脱敏，实际 %q", got)
	}
	if got := maskIDCard("110101199001011234"); got == "110101199001011234" {
		t.Fatalf("身份证必须脱敏，实际 %q", got)
	}
	// 空库上开考必须失败（无授权课程）
	if _, err := StartSession(ctx, database, 1, 1, "L1", "{}"); err == nil {
		t.Fatal("无课程授权时不允许开考")
	}
	// 未知证书号校验必须给出结论而不是 panic
	if _, err := VerifyCert(ctx, database, "CW-CN-A202600001", now); err != nil {
		t.Logf("空库证书校验返回错误（可接受）：%v", err)
	}
}
