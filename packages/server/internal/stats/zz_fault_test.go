package stats

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/cw-tc/server/internal/platform/db"
	"github.com/cw-tc/server/migrations"
)

// faultDB 建一个**独立**的内存库（不与其它用例共享 :memory:），避免 DROP TABLE
// 破坏同进程里其它测试的 schema。
func faultDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	dsn := fmt.Sprintf("file:fault-stats-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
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

func seedFaultStats(t *testing.T, database *sql.DB) {
	t.Helper()
	stmts := []string{
		`INSERT INTO major(id,name) VALUES(1,'样例专业')`,
		`INSERT INTO staff(id,account,name,role,password_hash,created_source) VALUES(1,'t','样例教师','teacher',X'01','seed')`,
		`INSERT INTO student(id,student_no,name,phone,id_card_hash,id_card_cipher,agreement_versions) VALUES(1,'S00000001','样例学员','13812345678',X'01',X'02','[]')`,
		`INSERT INTO course(id,course_code,source,name,line,major_id,status,teacher_id,price_cents) VALUES(1,'C1','platform','样例课程','main',1,'published',1,1000)`,
		`INSERT INTO lecture(id,course_id,no,title) VALUES(1,1,1,'第一讲')`,
		`INSERT INTO favorite(student_id,course_code,created_at) VALUES(1,'C1','2026-10-30T02:00:00Z')`,
	}
	for _, s := range stmts {
		if _, err := database.Exec(s); err != nil {
			t.Fatalf("seed 失败: %v\n%s", err, s)
		}
	}
}

// TestFaultInjectionStats 逐个 DROP 统计依赖的表，把「查询失败 → 返回错误」的
// 分支全部走一遍。这些分支在正常数据下永远不触发，是长期覆盖率空洞。
func TestFaultInjectionStats(t *testing.T) {
	ctx := context.Background()
	tables := []string{
		"course", "lecture", "course_view", "favorite", "lecture_progress",
		"exam_session", "certificate", "orders", "entitlement", "course_comment",
		"course_stat_daily",
	}
	calls := map[string]func(context.Context, *sql.DB) error{
		"Recompute": func(c context.Context, d *sql.DB) error {
			_, err := Recompute(c, d, "C1", time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC), time.Now())
			return err
		},
		"RecomputeAll": func(c context.Context, d *sql.DB) error {
			_, err := RecomputeAll(c, d, time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC), time.Now())
			return err
		},
		"Latest": func(c context.Context, d *sql.DB) error { _, err := Latest(c, d, "C1"); return err },
		"Range": func(c context.Context, d *sql.DB) error {
			_, err := Range(c, d, "C1", "2026-01-01", "2026-12-31")
			return err
		},
		"LatestForCourses": func(c context.Context, d *sql.DB) error {
			_, err := LatestForCourses(c, d, []string{"C1"})
			return err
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
				seedFaultStats(t, database)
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

// TestFaultStatsBranchDetails 覆盖不依赖故障注入的分支：空串日期、收藏兜底、
// 评分回填、count 的 target 回写。
func TestFaultStatsBranchDetails(t *testing.T) {
	ctx := context.Background()

	if _, ok := ParseDate(""); ok {
		t.Fatal("空串日期必须解析失败")
	}
	if _, ok := ParseDate("2026-13-01"); ok {
		t.Fatal("非法日期必须解析失败")
	}
	if got := DateOf(time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)); got != "2026-10-31" {
		t.Fatalf("UTC 20 点应折算成次日的 CST 日期，实际 %s", got)
	}

	database := faultDB(t)
	// 只有收藏、没有浏览埋点：收藏数要兜底抬升 views_uv（单调性断言）。
	stmts := []string{
		`INSERT INTO major(id,name) VALUES(1,'样例专业')`,
		`INSERT INTO staff(id,account,name,role,password_hash,created_source) VALUES(1,'t','样例教师','teacher',X'01','seed')`,
		`INSERT INTO student(id,student_no,name,phone,id_card_hash,id_card_cipher,agreement_versions) VALUES(1,'S00000001','样例学员','13812345678',X'01',X'02','[]')`,
		`INSERT INTO student(id,student_no,name,phone,id_card_hash,id_card_cipher,agreement_versions) VALUES(2,'S00000002','样例学员二','13912345678',X'03',X'02','[]')`,
		`INSERT INTO course(id,course_code,source,name,line,major_id,status,teacher_id,price_cents) VALUES(1,'C1','platform','样例课程','main',1,'published',1,0)`,
		`INSERT INTO favorite(student_id,course_code,created_at) VALUES(1,'C1','2026-10-30T02:00:00Z')`,
		`INSERT INTO favorite(student_id,course_code,created_at) VALUES(2,'C1','2026-10-30T02:00:00Z')`,
		`INSERT INTO course_comment(course_code,student_id,rating,status,created_at,body,nickname_shown) VALUES('C1',1,5,'visible','2026-10-30T02:00:00Z','这门课的讲解很清楚，练习也很扎实，值得推荐。','学员一')`,
	}
	for _, s := range stmts {
		if _, err := database.Exec(s); err != nil {
			t.Fatalf("seed 失败: %v\n%s", err, s)
		}
	}
	day := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	snap, err := Recompute(ctx, database, "C1", day, time.Now())
	if err != nil {
		t.Fatalf("重算失败: %v", err)
	}
	if snap.ViewsUV < snap.Favorites {
		t.Fatalf("views_uv(%d) 不得低于 favorites(%d)", snap.ViewsUV, snap.Favorites)
	}
	if snap.AvgRating == nil || snap.RatingCount != 1 {
		t.Fatalf("有可见评价时必须回填评分，实际 avg=%v count=%d", snap.AvgRating, snap.RatingCount)
	}

	// count 的 target 回写分支（生产调用都传 nil，只有测试能走到）
	var n int
	if got, err := count(ctx, database, `SELECT COUNT(*) FROM favorite`, &n); err != nil || got != n {
		t.Fatalf("count 回写异常: got=%d n=%d err=%v", got, n, err)
	}

	// 读回快照：avg_rating 非空 -> AvgRating 必须被还原
	if item, err := Latest(ctx, database, "C1"); err != nil || item == nil || item.AvgRating == nil {
		t.Fatalf("Latest 还原评分失败: item=%v err=%v", item, err)
	}
	if items, err := Range(ctx, database, "C1", snap.StatDate, snap.StatDate); err != nil || len(items) != 1 {
		t.Fatalf("Range 应能取到当日快照: n=%d err=%v", len(items), err)
	}
	if _, err := Recompute(ctx, database, "", day, time.Now()); err == nil {
		t.Fatal("空课程代码必须报错")
	}
	if list, err := LatestForCourses(ctx, database, nil); err != nil || len(list) != 0 {
		t.Fatalf("空入参应返回空表且不报错: %v %v", list, err)
	}
	if got := maxInt(1, 5, 3); got != 5 {
		t.Fatalf("maxInt 取最大值失败: %d", got)
	}
}
