package sysconfig

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cw-tc/server/internal/platform/db"
	"github.com/cw-tc/server/migrations"
)

func faultDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	dsn := fmt.Sprintf("file:fault-sysconfig-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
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

// TestFaultInjectionSysconfig DROP 配置表，把读写配置的失败兜底分支走一遍。
func TestFaultInjectionSysconfig(t *testing.T) {
	ctx := context.Background()
	storeCalls := map[string]func(context.Context, *Store) error{
		"Int": func(c context.Context, s *Store) error {
			_ = s.Int(c, KeyStatsDisplayThreshold, DefaultStatsDisplayThreshold)
			return nil
		},
		"List": func(c context.Context, s *Store) error { _, err := s.List(c); return err },
		"Get":  func(c context.Context, s *Store) error { _, err := s.Get(c, KeyOfflineValidDays); return err },
		"Set": func(c context.Context, s *Store) error {
			_, err := s.Set(c, KeyOfflineValidDays, 31, 1)
			return err
		},
	}
	t.Run("system_config_dropped", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("DROP system_config 后读写配置发生 panic：%v", r)
			}
		}()
		database := faultDB(t)
		if _, err := database.Exec(`DROP TABLE IF EXISTS "system_config"`); err != nil {
			t.Fatalf("DROP system_config 失败: %v", err)
		}
		store := New(database)
		for name, call := range storeCalls {
			name, call := name, call
			t.Run(name, func(t *testing.T) {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("%s 在配置表缺失时 panic：%v", name, r)
					}
				}()
				_ = call(ctx, store)
			})
		}
	})

	t.Run("nil_store_falls_back", func(t *testing.T) {
		if got := (&Store{}).Int(ctx, KeyStatsDisplayThreshold, 7); got != 7 {
			t.Fatalf("无库时应回退默认值 7，实际 %d", got)
		}
	})
}

// TestFaultSysconfigValidation 覆盖键白名单、阈值下限与类型强制转换。
func TestFaultSysconfigValidation(t *testing.T) {
	ctx := context.Background()
	database := faultDB(t)
	store := New(database)
	if _, err := database.Exec(`INSERT INTO staff(id,account,name,role,password_hash,created_source) VALUES(9,'op','操作人','teacher',X'01','seed')`); err != nil {
		t.Fatalf("seed 操作人失败: %v", err)
	}

	if _, err := store.Get(ctx, "unknown.key"); err != ErrUnknownKey {
		t.Fatalf("未知键应返回 ErrUnknownKey，实际 %v", err)
	}
	if _, err := store.Set(ctx, "unknown.key", 1, 1); err != ErrUnknownKey {
		t.Fatalf("未知键写入应返回 ErrUnknownKey，实际 %v", err)
	}
	if _, err := store.Set(ctx, KeyStatsDisplayThreshold, 1, 1); !errors.Is(err, ErrBadValue) {
		t.Fatalf("低于展示阈值下限应返回 ErrBadValue，实际 %v", err)
	}
	if _, err := store.Set(ctx, KeyOfflineValidDays, 9999, 1); !errors.Is(err, ErrBadValue) {
		t.Fatalf("超过离线有效期上限应返回 ErrBadValue，实际 %v", err)
	}
	if _, err := store.Set(ctx, KeyOfflineValidDays, "abc", 1); !errors.Is(err, ErrBadValue) {
		t.Fatalf("类型不符应返回 ErrBadValue，实际 %v", err)
	}
	item, err := store.Set(ctx, KeyOfflineValidDays, 45, 9)
	if err != nil {
		t.Fatalf("合法写入失败: %v", err)
	}
	if item.UpdatedBy == nil || *item.UpdatedBy != 9 {
		t.Fatalf("写入后应记录操作人，实际 %v", item.UpdatedBy)
	}
	if got := store.Int(ctx, KeyOfflineValidDays, DefaultOfflineValidDays); got != 45 {
		t.Fatalf("写入后应读到 45，实际 %d", got)
	}

	// coerceInt 的类型分支
	if _, err := coerceInt("int", "7", sql.NullInt64{}, sql.NullInt64{}); err != nil {
		t.Fatalf("字符串数字应接受: %v", err)
	}
	if _, err := coerceInt("int", struct{}{}, sql.NullInt64{}, sql.NullInt64{}); err == nil {
		t.Fatal("不可转换的类型必须报错")
	}
	if _, err := coerceInt("int", 5, sql.NullInt64{Int64: 10, Valid: true}, sql.NullInt64{}); err == nil {
		t.Fatal("低于下限必须报错")
	}
	if _, err := coerceInt("int", 50, sql.NullInt64{}, sql.NullInt64{Int64: 20, Valid: true}); err == nil {
		t.Fatal("高于上限必须报错")
	}
	if _, err := parseIntValue("not-a-number"); err == nil {
		t.Fatal("非数字串必须报错")
	}
	if !KnownKey(KeyCommentDisplayThreshold) || KnownKey("nope") {
		t.Fatal("配置键白名单判断错误")
	}
	if nullableInt64(sql.NullInt64{}) != nil {
		t.Fatal("无效值应返回 nil")
	}
	if v := nullableInt64(sql.NullInt64{Int64: 3, Valid: true}); v == nil || *v != 3 {
		t.Fatalf("有效值应返回指针 3，实际 %v", v)
	}
	if _, ok := envValue("not.a.real.key"); ok {
		t.Fatal("未设置的环境变量不应命中")
	}
}
