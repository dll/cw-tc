package notify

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
	dsn := fmt.Sprintf("file:fault-notify-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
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

// TestFaultInjectionNotify 逐个 DROP 表，把广播/通知链路上的「查询失败」分支走一遍。
func TestFaultInjectionNotify(t *testing.T) {
	ctx := context.Background()
	tables := []string{"broadcast", "notification", "notification_pref", "student", "entitlement", "course"}
	calls := map[string]func(context.Context, *sql.DB) error{
		"CreateBroadcast": func(c context.Context, d *sql.DB) error {
			_, err := CreateBroadcast(c, d, BroadcastInput{
				OperatorID: 1, Target: "all", Title: "标题", Body: "正文", IdempotencyKey: "fault-1",
			})
			return err
		},
		"ConfirmBroadcast": func(c context.Context, d *sql.DB) error { _, err := ConfirmBroadcast(c, d, 1, 1); return err },
		"recipientsAll":    func(c context.Context, d *sql.DB) error { _, err := recipients(c, d, "all", ""); return err },
		"recipientsCourse": func(c context.Context, d *sql.DB) error { _, err := recipients(c, d, "course", "C1"); return err },
		"recipientsMajor":  func(c context.Context, d *sql.DB) error { _, err := recipients(c, d, "major", "1"); return err },
		"ListNotifications": func(c context.Context, d *sql.DB) error {
			_, err := ListNotifications(c, d, 1, false, 10, 0)
			return err
		},
		"MarkRead":    func(c context.Context, d *sql.DB) error { return MarkRead(c, d, 1, 1) },
		"UnreadCount": func(c context.Context, d *sql.DB) error { _, err := UnreadCount(c, d, 1); return err },
		"MarkAllRead": func(c context.Context, d *sql.DB) error { _, err := MarkAllRead(c, d, 1); return err },
		"GetPrefs":    func(c context.Context, d *sql.DB) error { _, err := GetPrefs(c, d, 1); return err },
		"SetPrefs": func(c context.Context, d *sql.DB) error {
			return SetPrefs(c, d, 1, NotificationPrefs{BroadcastOptOut: true})
		},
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

// TestFaultNotifyTargetAndDefaults 覆盖不依赖故障的目标类型校验与默认分页。
func TestFaultNotifyTargetAndDefaults(t *testing.T) {
	ctx := context.Background()
	database := faultDB(t)
	if _, err := recipients(ctx, database, "unknown", ""); err != ErrTargetInvalid {
		t.Fatalf("未知目标类型必须返回 ErrTargetInvalid，实际 %v", err)
	}
	if _, err := ConfirmBroadcast(ctx, database, 0, 1); err != ErrBroadcastInput {
		t.Fatalf("非法入参必须返回 ErrBroadcastInput，实际 %v", err)
	}
	if _, err := CreateBroadcast(ctx, database, BroadcastInput{OperatorID: 1, Target: "bad", Title: "t", Body: "b", IdempotencyKey: "k"}); err != ErrBroadcastInput {
		t.Fatalf("非法目标必须返回 ErrBroadcastInput，实际 %v", err)
	}
	// limit<=0 走默认 20
	if list, err := ListNotifications(ctx, database, 1, true, 0, 0); err != nil || len(list) != 0 {
		t.Fatalf("空库分页应返回空列表: %v %v", list, err)
	}
	if prefs, err := GetPrefs(ctx, database, 1); err != nil || prefs.BroadcastOptOut {
		t.Fatalf("无偏好记录应返回默认值: %v %v", prefs, err)
	}
	if err := MarkRead(ctx, database, 1, 1); err != ErrNotificationNotFound {
		t.Fatalf("不存在的通知必须报未找到，实际 %v", err)
	}
	if n, err := MarkAllRead(ctx, database, 1); err != nil || n != 0 {
		t.Fatalf("空库批量已读应为 0: %v %v", n, err)
	}
	if !validTarget("all") || validTarget("nobody") {
		t.Fatal("目标类型白名单判断错误")
	}
}
