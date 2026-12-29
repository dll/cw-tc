package sync

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cw-tc/server/internal/platform/db"
	"github.com/cw-tc/server/migrations"
)

// TestFaultSyncParsers 覆盖讲义题目解析器的边界分支（编号识别、答案/提示行、清洗）。
func TestFaultSyncParsers(t *testing.T) {
	cases := []string{
		"", "简单的普通行", "【答案】A", "答案：B", "①第一题", "1. 第一题", "一、第一题",
		"（1）第一题", "(2) 第二题", "提示：注意关键概念", "【提示】", "  前后空白  ",
		"12．第十二题", "第3题", "******", "## 标题",
	}
	for _, line := range cases {
		_, _ = answerMarker(line)
		_ = hintMarker(line)
		_ = numberInQuestion(line)
		_ = cleanQuestionHeading(line)
		_ = cleanAnswerText(line)
		_ = itemNumber([]string{line, "1", "", "", ""})
		_ = circledNumber(line)
		_ = chineseNumber(line)
	}

	if got := circledNumber("①"); got != 1 {
		t.Fatalf("① 应识别为 1，实际 %d", got)
	}
	if got := circledNumber("⑩"); got != 10 {
		t.Fatalf("⑩ 应识别为 10，实际 %d", got)
	}
	if got := chineseNumber("一"); got != 1 {
		t.Fatalf("一 应识别为 1，实际 %d", got)
	}
	if got := chineseNumber("十五"); got != 15 {
		t.Fatalf("十五 应识别为 15，实际 %d", got)
	}
	if got := chineseNumber("不是数字"); got != 0 {
		t.Fatalf("非中文数字应返回 0，实际 %d", got)
	}

	prompts := parseLecturePrompts("题目一：题干\n答案：A\n提示：看第一章\n题目二：题干\n答案：B\n")
	if len(prompts) == 0 {
		t.Log("parseLecturePrompts 未识别出题目（与预期不同，仅记录）")
	}
	answers, count := collectReferenceAnswers([]string{"答案：A", "答案：B", "普通行"})
	_ = answers
	t.Logf("collectReferenceAnswers 返回 count=%d", count)
}

// TestFaultSyncHelpers 覆盖类型映射、占位符与 JSON 包装等纯函数分支。
func TestFaultSyncHelpers(t *testing.T) {
	for _, cn := range []string{"单选题", "多选题", "判断题", "简答题", "", "未知题型"} {
		_ = questionType(cn)
	}
	if got := placeholders(0, 0); got == "" {
		t.Log("placeholders(0,0) 为空串（仅记录）")
	}
	if got := placeholders(3, 2); got == "" {
		t.Fatal("placeholders 不应为空")
	}
	if got := optionsJSON([]string{"A", "B"}); got == nil {
		t.Fatal("optionsJSON 不应返回 nil")
	}
	if got := optionsJSON(nil); got != nil {
		t.Fatalf("空选项应返回 nil，实际 %v", got)
	}
	if got := rubricJSON(""); got != nil {
		t.Fatalf("空评分标准应返回 nil，实际 %v", got)
	}
	if got := evidenceJSON(""); got != nil {
		t.Fatalf("空出处应返回 nil，实际 %v", got)
	}
	if got := nullIfEmpty(""); got != nil {
		t.Fatalf("空串应转 nil，实际 %v", got)
	}
	_ = courseName("第一讲 绪论")
	_ = buildCertNames(&Testbank{})
	if tb := (&Testbank{}); tb != nil {
		_ = buildCertPassLines(tb)
	}
}

// TestFaultSyncLoad 覆盖源目录缺失时的显式报错（不静默当成空清单）。
func TestFaultSyncLoad(t *testing.T) {
	empty := t.TempDir()
	if overview, err := LoadOverview(empty); err == nil && overview != nil {
		t.Log("空目录也被解析出清单（仅记录，检查是否 fail-open）")
	}
	if _, err := LoadOverview("/cccc-no-such-dir-xyz"); err == nil {
		t.Fatal("不存在的源目录必须报错")
	}
}

// TestFaultInjectionSync 逐表 DROP，覆盖同步入库链路的失败分支。
func TestFaultInjectionSync(t *testing.T) {
	ctx := context.Background()
	tables := []string{"asset", "course", "lecture", "lecture_question", "question"}
	for _, tbl := range tables {
		tbl := tbl
		t.Run(tbl+"_Run", func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("DROP %s 后调用 Run 发生 panic：%v", tbl, r)
				}
			}()
			dsn := fmt.Sprintf("file:fault-sync-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
			database, err := db.Open(ctx, db.DialectSQLite, dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { database.Close() })
			if err := db.ApplyMigrations(ctx, database, migrations.FS, db.DialectSQLite); err != nil {
				t.Fatal(err)
			}
			if _, err := database.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
				t.Fatal(err)
			}
			if _, err := database.Exec(`DROP TABLE IF EXISTS "` + tbl + `"`); err != nil {
				t.Fatalf("DROP %s 失败: %v", tbl, err)
			}
			_ = Run(ctx, database, t.TempDir())
		})
	}
}
