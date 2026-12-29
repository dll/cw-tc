package staff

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
	dsn := fmt.Sprintf("file:fault-staff-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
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

// TestFaultInjectionStaff 逐表 DROP，覆盖登录/鉴权/改密/停用链路上的失败分支。
func TestFaultInjectionStaff(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	tables := []string{"staff", "staff_session", "course"}
	calls := map[string]func(context.Context, *sql.DB) error{
		"Login": func(c context.Context, d *sql.DB) error {
			_, _, err := Login(c, d, "admin", "Temp@123", now)
			return err
		},
		"Authenticate": func(c context.Context, d *sql.DB) error {
			_, err := Authenticate(c, d, "token", now)
			return err
		},
		"Profile": func(c context.Context, d *sql.DB) error { _, err := Profile(c, d, 1); return err },
		"Logout":  func(c context.Context, d *sql.DB) error { return Logout(c, d, "token", now) },
		"Create": func(c context.Context, d *sql.DB) error {
			_, err := Create(c, d, "a1", "新同事", RoleTeacher, "Temp@123", 1)
			return err
		},
		"Disable":        func(c context.Context, d *sql.DB) error { return Disable(c, d, 1) },
		"ChangePassword": func(c context.Context, d *sql.DB) error { return ChangePassword(c, d, 1, "Temp@123", "Next@123", now) },
		"SeedStaff": func(c context.Context, d *sql.DB) error {
			_, _, err := SeedStaff(c, d, "a2", "种子", RoleTeacher, "Temp@123")
			return err
		},
		"SeedAdmin": func(c context.Context, d *sql.DB) error {
			_, _, err := SeedAdmin(c, d, "a3", "管理员", "Temp@123")
			return err
		},
		"TransferCourse": func(c context.Context, d *sql.DB) error { return TransferCourse(c, d, 1, 2) },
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

// TestFaultStaffValidation 覆盖角色白名单、账号冲突与密码策略等纯参数分支。
func TestFaultStaffValidation(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	database := faultDB(t)

	if _, err := Create(ctx, database, "", "空账号", RoleTeacher, "Temp@123", 1); err != ErrStaffInput {
		t.Fatalf("空账号必须返回 ErrStaffInput，实际 %v", err)
	}
	if _, err := Create(ctx, database, "t1", "空密码", RoleTeacher, "", 1); err != ErrStaffInput {
		t.Fatalf("空密码必须返回 ErrStaffInput，实际 %v", err)
	}
	if _, err := Create(ctx, database, "t2", "非法角色", Role("root"), "Temp@123", 1); err != ErrRoleInvalid {
		t.Fatalf("非法角色必须返回 ErrRoleInvalid，实际 %v", err)
	}
	id, err := Create(ctx, database, "t3", "合规教师", RoleTeacher, "Temp@123", 0)
	if err != nil {
		t.Fatalf("合规创建应成功: %v", err)
	}
	if _, err := Create(ctx, database, "t3", "重复账号", RoleTeacher, "Temp@123", 1); err != ErrAccountExists {
		t.Fatalf("重复账号必须返回 ErrAccountExists，实际 %v", err)
	}
	if _, _, err := Login(ctx, database, "t3", "Wrong@123", now); err != ErrInvalidCredentials {
		t.Fatalf("错误密码必须返回 ErrInvalidCredentials，实际 %v", err)
	}
	if _, _, err := Login(ctx, database, "nobody", "Temp@123", now); err != ErrInvalidCredentials {
		t.Fatalf("不存在的账号必须返回 ErrInvalidCredentials，实际 %v", err)
	}
	if _, _, err := Login(ctx, database, "t3", "Temp@123", now); err != nil {
		t.Fatalf("正确密码应登录成功: %v", err)
	}
	if err := ChangePassword(ctx, database, id, "Wrong@123", "Next@123", now); err != ErrInvalidCredentials {
		t.Fatalf("旧密码错误必须返回 ErrInvalidCredentials，实际 %v", err)
	}
	if err := ChangePassword(ctx, database, id, "Temp@123", "Next@123", now); err != nil {
		t.Fatalf("旧密码正确应改密成功: %v", err)
	}
	if err := ChangePassword(ctx, database, id, "Next@123", "Another@123", now); err != nil {
		t.Fatalf("连续改密应成功: %v", err)
	}
	if !validRole(RoleTeacher) || !validRole(RoleAdminOps) || validRole(Role("x")) {
		t.Fatal("角色白名单判断错误")
	}
	if hashPassword("Temp@123") == hashPassword("Temp@124") {
		t.Fatal("不同密码的哈希必须不同")
	}
	if err := Disable(ctx, database, 999); err == nil {
		t.Fatal("停用不存在的账号必须报错")
	}
	if err := Logout(ctx, database, "no-such-token", now); err != nil {
		t.Fatalf("登出未知 token 应幂等成功: %v", err)
	}
}
