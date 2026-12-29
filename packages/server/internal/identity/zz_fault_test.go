package identity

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
	dsn := fmt.Sprintf("file:fault-identity-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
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

func faultService(database *sql.DB) *Service {
	return NewService(database,
		[]byte("01234567890123456789012345678901"),
		[]byte("hmac-key-for-cwtc-tests-012345678901234"))
}

// TestFaultInjectionIdentity 逐表 DROP，覆盖注册/登录/会话/改密/重置链路的失败分支。
func TestFaultInjectionIdentity(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	tables := []string{"notification", "sms_code", "student", "student_session"}
	calls := map[string]func(context.Context, *Service) error{
		"Register": func(c context.Context, s *Service) error {
			_, err := s.Register(c, RegisterInput{Name: "样例学员", Phone: "13812345678", IDCard: "110101199001011237", Password: "Password1"})
			return err
		},
		"CompleteIdentity": func(c context.Context, s *Service) error {
			return s.CompleteIdentity(c, 1, "110101199001011237")
		},
		"Login": func(c context.Context, s *Service) error {
			_, err := s.Login(c, "13812345678", "Password1")
			return err
		},
		"LoginBySMS": func(c context.Context, s *Service) error {
			_, err := s.LoginBySMS(c, "13812345678", "123456", now)
			return err
		},
		"Authenticate":  func(c context.Context, s *Service) error { _, err := s.Authenticate(c, "token", now); return err },
		"CreateSession": func(c context.Context, s *Service) error { _, err := s.CreateSession(c, 1, now); return err },
		"SessionWithUa": func(c context.Context, s *Service) error {
			_, err := s.CreateSessionWithDevice(c, 1, "UA", "127.0.0.1", now)
			return err
		},
		"ListSessions":   func(c context.Context, s *Service) error { _, err := s.ListSessions(c, 1, "token", now); return err },
		"VerifySession":  func(c context.Context, s *Service) error { _, err := s.VerifySession(c, "token", now); return err },
		"RevokeSession":  func(c context.Context, s *Service) error { return s.RevokeSession(c, "token") },
		"RevokeByID":     func(c context.Context, s *Service) error { return s.RevokeSessionByID(c, 1, 1) },
		"RevokeAll":      func(c context.Context, s *Service) error { return s.RevokeAllSessions(c, 1) },
		"ChangePassword": func(c context.Context, s *Service) error { return s.ChangePassword(c, 1, "Old1pass", "New1pass") },
		"ResetBySMS": func(c context.Context, s *Service) error {
			return s.ResetPasswordBySMS(c, "13812345678", "123456", "New1pass", now)
		},
		"RebindPhone": func(c context.Context, s *Service) error {
			return s.RebindPhone(c, 1, "111111", "13912345678", "222222", now)
		},
		"MaskedIDCard": func(c context.Context, s *Service) error { _, err := s.MaskedIDCard(c, 1); return err },
		"RevealIDCard": func(c context.Context, s *Service) error { _, err := s.RevealIDCard(c, 1); return err },
		"Anonymize":    func(c context.Context, s *Service) error { return s.AnonymizeAccount(c, 1) },
		"AdminResetCode": func(c context.Context, s *Service) error {
			_, _, _, err := s.CreateAdminResetCode(c, 1, 1, now)
			return err
		},
		"ResetByAdminCode": func(c context.Context, s *Service) error {
			return s.ResetPasswordByAdminCode(c, "13812345678", "000000", "New1pass", now)
		},
		"ResetByIdentity": func(c context.Context, s *Service) error {
			return s.ResetPasswordByIdentity(c, "13812345678", "110101199001011237", "New1pass", now)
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
				if _, err := database.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
					t.Fatal(err)
				}
				if _, err := database.Exec(`DROP TABLE IF EXISTS "` + tbl + `"`); err != nil {
					t.Fatalf("DROP %s 失败: %v", tbl, err)
				}
				_ = call(ctx, faultService(database))
			})
		}
	}
}

// TestFaultIdentityValidation 覆盖手机号/身份证/密码校验与加解密边界。
func TestFaultIdentityValidation(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	if err := ValidatePhone(""); err == nil {
		t.Fatal("空手机号必须报错")
	}
	if err := ValidatePhone("12345"); err == nil {
		t.Fatal("非法手机号必须报错")
	}
	if err := ValidatePhone("13812345678"); err != nil {
		t.Fatalf("合法手机号应通过: %v", err)
	}
	if err := ValidateIDCard("1101011990"); err == nil {
		t.Fatal("截断身份证必须报错")
	}
	_ = ValidateIDCard("110101199001011237")
	if err := ValidatePassword("短"); err == nil {
		t.Fatal("过短密码必须报错")
	}
	if err := ValidatePassword("Password1"); err != nil {
		t.Fatalf("合规密码应通过: %v", err)
	}
	if err := ValidatePasswordAgainstIDCard("110101199001011237", "110101199001011237"); err == nil {
		t.Fatal("密码与身份证相同必须被拒")
	}

	encKey := []byte("01234567890123456789012345678901")
	hmacKey := []byte("hmac-key-for-cwtc-tests-012345678901234")
	cipher, digest, err := ProtectIDCard("110101199001011237", encKey, hmacKey)
	if err != nil || len(cipher) == 0 || len(digest) == 0 {
		t.Fatalf("身份证加密失败: %v", err)
	}
	plain, err := UnprotectIDCard(cipher, encKey)
	if err != nil || plain != "110101199001011237" {
		t.Fatalf("解密还原失败: %q %v", plain, err)
	}
	if _, _, err := ProtectIDCard("", encKey, hmacKey); err == nil {
		t.Fatal("空身份证加密必须报错")
	}
	if _, _, err := ProtectIDCard("110101199001011237", nil, hmacKey); err == nil {
		t.Fatal("缺少密钥必须报错")
	}
	if _, err := UnprotectIDCard([]byte("garbage"), encKey); err == nil {
		t.Fatal("坏密文解密必须报错")
	}

	database := faultDB(t)
	service := faultService(database)
	if err := service.ResetPasswordByAdminCode(ctx, "", "", "", now); err == nil {
		t.Fatal("空入参必须报错")
	}
	if _, _, _, err := service.CreateAdminResetCode(ctx, 0, 1, now); err == nil {
		t.Fatal("非法学员 ID 必须报错")
	}
	if _, err := randomResetCode(6); err != nil {
		t.Fatalf("生成重置码失败: %v", err)
	}
	if _, err := newServiceNil().Login(ctx, "13812345678", "Password1"); err == nil {
		t.Fatal("无数据库时必须报错")
	}
}

func newServiceNil() *Service {
	return NewService(nil,
		[]byte("01234567890123456789012345678901"),
		[]byte("hmac-key-for-cwtc-tests-012345678901234"))
}
