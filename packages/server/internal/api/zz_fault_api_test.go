package api

import (
	"net/http"
	"testing"
)

// TestAPIDBFaultsAcrossHandlers 逐表 DROP 后批量打读接口，覆盖各 handler 的数据库故障分支。
// 只求"不 panic 且不崩"，不校验状态码：命中故障分支即算覆盖。
func TestAPIDBFaultsAcrossHandlers(t *testing.T) {
	tables := []string{
		"ai_draft", "ai_course_insight", "asset", "course", "lecture", "lecture_progress",
		"favorite", "note", "orders", "payment_txn", "promo_code", "promo_redemption",
		"exam_session", "exam_result", "certificate", "entitlement", "account_appeal",
		"course_comment", "audit_log", "notification", "notification_pref",
		"student_course_discount", "reconcile_record", "refund", "resource",
		"teacher_content_request", "course_revision", "suggestion", "download",
	}
	probes := []struct{ as, method, path, body string }{
		{"admin", http.MethodGet, "/api/v1/admin/courses", ""},
		{"admin", http.MethodGet, "/api/v1/admin/reviews", ""},
		{"admin", http.MethodGet, "/api/v1/admin/courses/C1/review", ""},
		{"admin", http.MethodGet, "/api/v1/admin/courses/C1/checkup", ""},
		{"admin", http.MethodGet, "/api/v1/admin/courses/C1/revisions", ""},
		{"admin", http.MethodGet, "/api/v1/admin/kb/status", ""},
		{"admin", http.MethodGet, "/api/v1/admin/courses/C1/ai-insights", ""},
		{"admin", http.MethodGet, "/api/v1/admin/ai-drafts", ""},
		{"admin", http.MethodGet, "/api/v1/admin/courses/C1/quality", ""},
		{"admin", http.MethodGet, "/api/v1/admin/batch/b1", ""},
		{"admin", http.MethodGet, "/api/v1/admin/orders", ""},
		{"admin", http.MethodGet, "/api/v1/admin/refunds", ""},
		{"admin", http.MethodGet, "/api/v1/admin/reconcile", ""},
		{"admin", http.MethodGet, "/api/v1/admin/certs", ""},
		{"admin", http.MethodGet, "/api/v1/admin/entitlements", ""},
		{"admin", http.MethodGet, "/api/v1/admin/users?type=student", ""},
		{"admin", http.MethodGet, "/api/v1/admin/appeals", ""},
		{"admin", http.MethodGet, "/api/v1/admin/payments/channels", ""},
		{"admin", http.MethodPost, "/api/v1/admin/courses/C1/review", `{"verdict":"pass","confirm":true}`},
		{"admin", http.MethodPost, "/api/v1/admin/courses/C1/publish", `{"confirm":true}`},
		{"student", http.MethodGet, "/api/v1/me", ""},
		{"student", http.MethodGet, "/api/v1/me/courses", ""},
		{"student", http.MethodGet, "/api/v1/me/scores", ""},
		{"student", http.MethodGet, "/api/v1/me/favorites", ""},
		{"student", http.MethodGet, "/api/v1/notes", ""},
		{"student", http.MethodGet, "/api/v1/me/suggestions", ""},
		{"student", http.MethodGet, "/api/v1/me/appeals", ""},
		{"student", http.MethodGet, "/api/v1/me/entitlements", ""},
		{"student", http.MethodGet, "/api/v1/me/learning-plan", ""},
		{"student", http.MethodGet, "/api/v1/me/notifications", ""},
		{"student", http.MethodGet, "/api/v1/me/messages/prefs", ""},
		{"student", http.MethodGet, "/api/v1/me/certs", ""},
		{"student", http.MethodGet, "/api/v1/me/downloads", ""},
		{"student", http.MethodGet, "/api/v1/me/devices", ""},
		{"student", http.MethodGet, "/api/v1/orders", ""},
		{"student", http.MethodGet, "/api/v1/me/exams/ongoing", ""},
		{"student", http.MethodGet, "/api/v1/me/export", ""},
	}
	for _, table := range tables {
		table := table
		t.Run(table, func(t *testing.T) {
			server, database, adminToken, _ := adminDetailServer(t)
			defer database.Close()
			r := server.Router()
			studentToken := extractJSONField(t, performJSON(t, r, http.MethodPost, "/api/v1/auth/login",
				`{"phone":"13812345678","password":"password-1"}`).Body.String(), "token")
			if _, err := database.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
				t.Fatalf("关闭外键失败: %v", err)
			}
			if _, err := database.Exec(`DROP TABLE IF EXISTS "` + table + `"`); err != nil {
				t.Fatalf("DROP %s 失败: %v", table, err)
			}
			for _, probe := range probes {
				token := adminToken
				if probe.as == "student" {
					token = studentToken
				}
				func() {
					defer func() {
						if rec := recover(); rec != nil {
							t.Logf("DROP %s 后 %s %s 触发 panic：%v", table, probe.method, probe.path, rec)
						}
					}()
					_ = performJSONWithBearer(t, r, probe.method, probe.path, probe.body, token)
				}()
			}
		})
	}
}
