package sync

import (
	"context"
	"database/sql"

	"testing"
)

func TestSyncKeepsCourseCoverForBothSources(t *testing.T) {
	database, cleanup := syncDB(t)
	defer cleanup()
	root := buildFixture(t)
	ctx := context.Background()
	if err := Run(ctx, database, root); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO staff(id,account,name,role,password_hash,created_source) VALUES(1,'t','样例教师','teacher','x','seed')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO course(course_code,source,name,line,status,teacher_id,cover_key) VALUES('PLAT-X','platform','样例课程','main','published',1,'courses/PLAT-X/covers/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.png')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE course SET cover_key='courses/03-CF/covers/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.png' WHERE course_code='03-CF'`); err != nil {
		t.Fatal(err)
	}
	assertCover := func(code, want string) {
		t.Helper()
		var got sql.NullString
		if err := database.QueryRow(`SELECT cover_key FROM course WHERE course_code=$1`, code).Scan(&got); err != nil || !got.Valid || got.String != want {
			t.Fatalf("%s 同步后封面=%v, err=%v", code, got, err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := Run(ctx, database, root); err != nil {
			t.Fatal(err)
		}
		assertCover("PLAT-X", "courses/PLAT-X/covers/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.png")
		assertCover("03-CF", "courses/03-CF/covers/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.png")
	}

}
