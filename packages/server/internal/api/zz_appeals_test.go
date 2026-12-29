package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
)

func appealIDFrom(t *testing.T, raw string) int64 {
	t.Helper()
	var payload struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("解析申诉响应失败: %v %s", err, raw)
	}
	if payload.Data.ID <= 0 {
		t.Fatalf("申诉响应缺少 id: %s", raw)
	}
	return payload.Data.ID
}

// TestAppealsLifecycle 覆盖学员提交/查看申诉、管理员分页查询与处理（含封禁申诉自动解封）。
func TestAppealsLifecycle(t *testing.T) {
	server, database, adminToken, _ := adminDetailServer(t)
	defer database.Close()
	r := server.Router()

	studentToken := extractJSONField(t, performJSON(t, r, http.MethodPost, "/api/v1/auth/login",
		`{"phone":"13812345678","password":"password-1"}`).Body.String(), "token")

	// 参数校验：类型非法、正文过短。
	bad := performJSONWithBearer(t, r, http.MethodPost, "/api/v1/me/appeals", `{"kind":"bad","content_text":"太短"}`, studentToken)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("非法申诉应 400，实际 %d %s", bad.Code, bad.Body.String())
	}
	// 正常提交（封禁申诉）。
	submit := performJSONWithBearer(t, r, http.MethodPost, "/api/v1/me/appeals",
		`{"kind":"ban","content_text":"我的账号被误封，请管理员复核并解除限制。"}`, studentToken)
	if submit.Code != http.StatusOK {
		t.Fatalf("提交申诉失败: %d %s", submit.Code, submit.Body.String())
	}
	appealPath := "/api/v1/admin/appeals/" + strconv.FormatInt(appealIDFrom(t, submit.Body.String()), 10) + "/handle"

	// 学员查看自己的申诉。
	mine := performJSONWithBearer(t, r, http.MethodGet, "/api/v1/me/appeals", "", studentToken)
	if mine.Code != http.StatusOK || !containsAll(mine.Body.String(), `"kind":"ban"`, `"status":"pending"`) {
		t.Fatalf("学员申诉列表异常: %d %s", mine.Code, mine.Body.String())
	}

	// 管理员列表：状态非法 / 分页非法 / 正常分页。
	if got := performJSONWithBearer(t, r, http.MethodGet, "/api/v1/admin/appeals?status=weird", "", adminToken); got.Code != http.StatusBadRequest {
		t.Fatalf("非法状态应 400，实际 %d", got.Code)
	}
	if got := performJSONWithBearer(t, r, http.MethodGet, "/api/v1/admin/appeals?limit=0", "", adminToken); got.Code != http.StatusBadRequest {
		t.Fatalf("非法分页应 400，实际 %d", got.Code)
	}
	if got := performJSONWithBearer(t, r, http.MethodGet, "/api/v1/admin/appeals?status=pending&limit=10&offset=0", "", adminToken); got.Code != http.StatusOK ||
		!containsAll(got.Body.String(), `"phone_masked"`) {
		t.Fatalf("管理员申诉列表异常: %d %s", got.Code, got.Body.String())
	}

	// 处理：编号非法 / 参数不全 / 不存在。
	if got := performJSONWithBearer(t, r, http.MethodPost, "/api/v1/admin/appeals/abc/handle", `{"status":"accepted","result_note":"x","confirm":true}`, adminToken); got.Code != http.StatusBadRequest {
		t.Fatalf("非法编号应 400，实际 %d", got.Code)
	}
	if got := performJSONWithBearer(t, r, http.MethodPost, "/api/v1/admin/appeals/1/handle", `{"status":"ok","confirm":true}`, adminToken); got.Code != http.StatusBadRequest {
		t.Fatalf("非法处理参数应 400，实际 %d", got.Code)
	}
	if got := performJSONWithBearer(t, r, http.MethodPost, "/api/v1/admin/appeals/9999/handle", `{"status":"accepted","result_note":"同意","confirm":true}`, adminToken); got.Code != http.StatusNotFound {
		t.Fatalf("不存在的申诉应 404，实际 %d", got.Code)
	}

	// 先把学员置为 banned，再通过封禁申诉自动解封。
	if _, err := database.Exec(`UPDATE student SET status='banned' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	accepted := performJSONWithBearer(t, r, http.MethodPost, appealPath,
		`{"status":"accepted","result_note":"核实为误封，已解封","confirm":true}`, adminToken)
	if accepted.Code != http.StatusOK {
		t.Fatalf("处理申诉失败: %d %s", accepted.Code, accepted.Body.String())
	}
	var status string
	if err := database.QueryRow(`SELECT status FROM student WHERE id=1`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "active" {
		t.Fatalf("封禁申诉通过后应自动解封，实际状态 %s", status)
	}

	// 重复处理同一申诉 → 409。
	if again := performJSONWithBearer(t, r, http.MethodPost, appealPath,
		`{"status":"rejected","result_note":"重复处理","confirm":true}`, adminToken); again.Code != http.StatusConflict {
		t.Fatalf("重复处理应 409，实际 %d %s", again.Code, again.Body.String())
	}

	// 已处理列表过滤。
	if got := performJSONWithBearer(t, r, http.MethodGet, "/api/v1/admin/appeals?status=accepted", "", adminToken); got.Code != http.StatusOK ||
		!containsAll(got.Body.String(), `"status":"accepted"`) {
		t.Fatalf("已处理列表异常: %d %s", got.Code, got.Body.String())
	}
}
