package knowledge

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
	dsn := fmt.Sprintf("file:fault-knowledge-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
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

// TestFaultInjectionKnowledge 逐表 DROP，覆盖知识库构建/检索的失败分支。
func TestFaultInjectionKnowledge(t *testing.T) {
	ctx := context.Background()
	tables := []string{"asset", "course", "knowledge_chunk", "lecture"}
	calls := map[string]func(context.Context, *sql.DB) error{
		"BuildCourse": func(c context.Context, d *sql.DB) error { _, err := BuildCourse(c, d, t.TempDir(), "C1"); return err },
		"collect":     func(c context.Context, d *sql.DB) error { _, err := collect(c, d, t.TempDir(), "C1", 1); return err },
		"Search": func(c context.Context, d *sql.DB) error {
			_, err := Search(c, d, "C1", 1, []string{"关键词"}, 10)
			return err
		},
		"ListStatus": func(c context.Context, d *sql.DB) error { _, err := ListStatus(c, d, "C1"); return err },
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

// TestFaultKnowledgeSplitText 覆盖切片函数的边界（空串 / 超长 / 多段）。
func TestFaultKnowledgeSplitText(t *testing.T) {
	if got := splitText("", 10); len(got) != 0 {
		t.Fatalf("空文本应切出空切片，实际 %v", got)
	}
	long := ""
	for i := 0; i < 50; i++ {
		long += "字"
	}
	parts := splitText(long, 10)
	if len(parts) < 5 {
		t.Fatalf("50 字按 10 字切分应至少 5 段，实际 %d 段", len(parts))
	}
	for _, p := range parts {
		if len([]rune(p)) > 10 {
			t.Fatalf("切分结果超出上限：%q 长度 %d", p, len([]rune(p)))
		}
	}
	if got := splitText("短句", 10); len(got) != 1 || got[0] != "短句" {
		t.Fatalf("短文本应原样保留，实际 %v", got)
	}
	ctx := context.Background()
	database := faultDB(t)
	if _, err := Search(ctx, database, "C1", 0, nil, 0); err != nil {
		t.Fatalf("空关键词检索应返回空结果而非报错: %v", err)
	}
	if list, err := ListStatus(ctx, database, ""); err != nil || len(list) != 0 {
		t.Fatalf("空课程代码应返回空状态表: %v %v", list, err)
	}
}
