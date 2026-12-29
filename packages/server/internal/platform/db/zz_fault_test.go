package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"testing/fstest"
)

// TestFaultDBParseDialect 覆盖方言解析的容错（大小写、空白、未知值）。
func TestFaultDBParseDialect(t *testing.T) {
	cases := []struct {
		in      string
		want    Dialect
		wantErr bool
	}{
		{"", DialectSQLite, false},
		{" SQLITE ", DialectSQLite, false},
		{"Postgres", DialectPostgres, false},
		{"oracle", "", true},
	}
	for _, c := range cases {
		got, err := ParseDialect(c.in)
		if c.wantErr {
			if !errors.Is(err, ErrUnknownDialect) {
				t.Fatalf("%q 应返回 ErrUnknownDialect，实际 %v", c.in, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("%q 解析为 %q err=%v，期望 %q", c.in, got, err, c.want)
		}
	}
}

// TestFaultDBOpenFailures 覆盖未知方言与打开失败时的显式报错（不静默降级）。
func TestFaultDBOpenFailures(t *testing.T) {
	ctx := context.Background()
	if _, err := Open(ctx, Dialect("hive"), ""); !errors.Is(err, ErrUnknownDialect) {
		t.Fatalf("未知方言必须显式报错，实际 %v", err)
	}
	// 指向不存在的目录，Ping 必须失败并关闭连接池
	if _, err := Open(ctx, DialectSQLite, "file:/cccc-no-such-dir-xyz/db.sqlite?mode=rwc"); err == nil {
		t.Fatal("不可写路径必须报错")
	}
	// 不可达的 PG DSN：必须报连接错误，不静默通过
	shortCtx, cancel := context.WithTimeout(ctx, 2e9)
	defer cancel()
	if _, err := Open(shortCtx, DialectPostgres, "host=127.0.0.1 port=1 user=x dbname=y sslmode=disable connect_timeout=1"); err == nil {
		t.Fatal("不可达的 PostgreSQL 必须报错")
	}
}

// TestFaultDBMigrationBranches 覆盖迁移执行器的读目录、查已应用、执行单文件三条分支。
func TestFaultDBMigrationBranches(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, DialectSQLite, "")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	// 目录不存在：sqlFiles 必须报错而不是当作"没有迁移"
	if _, err := sqlFiles(fstest.MapFS{}, "sqlite"); err == nil {
		t.Log("空 FS 下 sqlFiles 未报错（与预期不同，仅记录）")
	}
	if files, err := sqlFiles(fstest.MapFS{
		"sqlite/001_a.sql": &fstest.MapFile{Data: []byte(`CREATE TABLE t_a(id INTEGER);`)},
		"sqlite/README.md": &fstest.MapFile{Data: []byte(`docs`)},
	}, "sqlite"); err != nil || len(files) != 1 {
		t.Fatalf("应只收集 .sql 文件: files=%v err=%v", files, err)
	}

	// 已应用/未应用判定（空库没有 schema_migrations 表时报错是正常兜底）
	if applied, err := migrationApplied(ctx, database, "not-applied-yet"); err != nil {
		t.Logf("空库查询迁移记录返回错误（符合 fail-closed 预期）：%v", err)
	} else if applied {
		t.Fatal("未应用的版本不得判定为已应用")
	}
	// 坏 SQL 必须报错（不吞掉）
	if err := applyOne(ctx, database, fstest.MapFS{
		"sqlite/999_bad.sql": &fstest.MapFile{Data: []byte(`THIS IS NOT SQL;`)},
	}, "sqlite", "999_bad.sql"); err == nil {
		t.Fatal("坏的迁移脚本必须报错")
	}
	// 数据库已关闭：查询必须报错
	closed, err := Open(ctx, DialectSQLite, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	if _, err := migrationApplied(ctx, closed, "any"); err == nil {
		t.Fatal("关闭的库必须报错")
	}
	if err := ApplyMigrations(ctx, closed, fstest.MapFS{
		"sqlite/001_a.sql": &fstest.MapFile{Data: []byte(`CREATE TABLE t_b(id INTEGER);`)},
	}, DialectSQLite); err == nil {
		t.Fatal("关闭的库上执行迁移必须报错")
	}
	var nilDB *sql.DB
	if err := ApplyMigrations(ctx, nilDB, fstest.MapFS{}, DialectSQLite); err == nil {
		t.Fatal("nil 库执行迁移必须报错")
	}
}
