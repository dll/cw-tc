package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strconv"
	"testing"

	"github.com/cw-tc/server/internal/staff"
)

func coverLogin(t *testing.T, s *Server, name string) string {
	t.Helper()
	got := performJSON(t, s.Router(), http.MethodPost, "/api/v1/admin/login", `{"account":"`+name+`","password":"Temp@123"}`)
	if got.Code != 200 {
		t.Fatalf("登录 %s: %d %s", name, got.Code, got.Body.String())
	}
	return extractJSONField(t, got.Body.String(), "token")
}
func coverUpload(t *testing.T, s *Server, route, token, reason, filename, mime string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if reason != "" {
		_ = writer.WriteField("reason", reason)
	}
	h := make(textproto.MIMEHeader)
	h["Content-Disposition"] = []string{`form-data; name="file"; filename="` + filename + `"`}
	h["Content-Type"] = []string{mime}
	part, err := writer.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, route, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	result := httptest.NewRecorder()
	s.Router().ServeHTTP(result, req)
	return result
}
func TestCoverWriteReviewAndPermissions(t *testing.T) {
	s, database, _ := coverTestServer(t)
	for _, entry := range []struct {
		name string
		role staff.Role
	}{{"admin1", staff.RoleAdminOps}, {"admin2", staff.RoleAdminSuper}, {"teacher1", staff.RoleTeacher}, {"teacher2", staff.RoleTeacher}} {
		if _, err := staff.Create(t.Context(), database, entry.name, "样例人员", entry.role, "Temp@123", 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.Exec(`INSERT INTO course(course_code,source,name,line,status,price_cents,content_version,teacher_id) VALUES('PLAT01','platform','样例课','main','building',0,1,3)`); err != nil {
		t.Fatal(err)
	}
	admin := coverLogin(t, s, "admin1")
	reviewer := coverLogin(t, s, "admin2")
	teacher := coverLogin(t, s, "teacher1")
	other := coverLogin(t, s, "teacher2")
	var imageBuf bytes.Buffer
	if err := png.Encode(&imageBuf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	imageBytes := imageBuf.Bytes()
	testCase := func(method, path, body, token string, want int) *httptest.ResponseRecorder {
		t.Helper()
		got := performJSONWithBearer(t, s.Router(), method, path, body, token)
		if got.Code != want {
			t.Fatalf("%s %s: got %d want %d %s", method, path, got.Code, want, got.Body.String())
		}
		return got
	}
	testCase("DELETE", "/api/v1/teacher/courses/PLAT01/cover", "", other, 403)
	testCase("DELETE", "/api/v1/teacher/courses/COVER01/cover", "", teacher, 403)
	if got := coverUpload(t, s, "/api/v1/admin/courses/COVER01/cover", admin, "文件检测", "a.gif", "image/gif", imageBytes); got.Code != 415 {
		t.Fatalf("GIF 应拒绝: %d", got.Code)
	}
	if got := coverUpload(t, s, "/api/v1/admin/courses/COVER01/cover", admin, "文件检测", "a.png", "image/png", bytes.Repeat([]byte("x"), coverMaxBytes+1)); got.Code != 413 {
		t.Fatalf("大文件应拒绝: %d", got.Code)
	}
	if got := coverUpload(t, s, "/api/v1/admin/courses/COVER01/cover", admin, "文件检测", "a.png", "image/png", []byte("broken")); got.Code != 415 {
		t.Fatalf("签名伪装应拒绝: %d", got.Code)
	}
	if got := coverUpload(t, s, "/api/v1/admin/courses/COVER01/cover", admin, "文件检测", "a.png", "image/png", nil); got.Code != 422 {
		t.Fatalf("空文件应拒绝: %d", got.Code)
	}
	if got := coverUpload(t, s, "/api/v1/admin/courses/COVER01/cover", admin, "文件检测", "a.png", "image/jpeg", imageBytes); got.Code != 415 {
		t.Fatalf("MIME 不一致应拒绝: %d", got.Code)
	}
	if got := coverUpload(t, s, "/api/v1/teacher/courses/PLAT01/cover", teacher, "", "a.png", "image/png", imageBytes); got.Code != 200 {
		t.Fatalf("教师上传: %d %s", got.Code, got.Body.String())
	}
	testCase("GET", "/api/v1/teacher/courses/PLAT01", "", teacher, 200)
	testCase("GET", "/api/v1/teacher/courses/PLAT01", "", other, 403)
	if got := coverUpload(t, s, "/api/v1/teacher/courses/PLAT01/cover", other, "", "a.png", "image/png", imageBytes); got.Code != 403 {
		t.Fatalf("跨课上传: %d", got.Code)
	}
	if got := coverUpload(t, s, "/api/v1/admin/courses/COVER01/cover", admin, "复核素材", "a.png", "image/png", imageBytes); got.Code != 202 {
		t.Fatalf("候审上传: %d %s", got.Code, got.Body.String())
	} else {
		var response struct {
			Data struct {
				ReviewID int64 `json:"review_id"`
			}
		}
		if err := json.Unmarshal(got.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		id := response.Data.ReviewID
		if id < 1 {
			t.Fatal("无待审编号")
		}
		var old sql.NullString
		if err := database.QueryRow(`SELECT cover_key FROM course WHERE course_code='COVER01'`).Scan(&old); err != nil || old.Valid {
			t.Fatalf("候审不得切换 %v %v", old, err)
		}
		reviewPath := "/api/v1/admin/courses/COVER01/cover/reviews/" + strconv.FormatInt(id, 10)
		previewPath := reviewPath + "/preview"
		if got := performJSONWithBearer(t, s.Router(), "GET", previewPath, "", reviewer); got.Code != 200 {
			t.Fatalf("候审预览: %d %s", got.Code, got.Body.String())
		}
		testCase("POST", reviewPath, `{"verdict":"approved","reason":"复核通过","confirm":true}`, admin, 403)
		testCase("POST", reviewPath, `{"verdict":"rejected","reason":"不通过","confirm":true}`, reviewer, 200)
		if got := performJSONWithBearer(t, s.Router(), "GET", previewPath, "", reviewer); got.Code != 404 {
			t.Fatalf("已驳回候审图应不可读: %d", got.Code)
		}
		testCase("POST", reviewPath, `{"verdict":"approved","reason":"重复","confirm":true}`, reviewer, 409)
	}
	if got := coverUpload(t, s, "/api/v1/admin/courses/COVER01/cover", admin, "审核", "a.png", "image/png", imageBytes); got.Code != 202 {
		t.Fatalf("二次候审: %d", got.Code)
	} else {
		var response struct {
			Data struct {
				ReviewID int64 `json:"review_id"`
			}
		}
		_ = json.Unmarshal(got.Body.Bytes(), &response)
		path := "/api/v1/admin/courses/COVER01/cover/reviews/" + strconv.FormatInt(response.Data.ReviewID, 10)
		testCase("POST", path, `{"verdict":"approved","reason":"营销素材已检查","confirm":true}`, reviewer, 200)
		pub := coverRequest(s, "GET", "/api/v1/courses/COVER01/cover", "")
		if pub.Code != 200 {
			t.Fatalf("复核后公开: %d", pub.Code)
		}
	}
	testCase("DELETE", "/api/v1/admin/courses/COVER01/cover", `{"reason":"清除"}`, admin, 202)
	if got := coverRequest(s, "GET", "/api/v1/courses/COVER01/cover", ""); got.Code != 200 {
		t.Fatalf("候审清除不可即时切换: %d", got.Code)
	}
}
