package identity

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestAdminResetHappyPath 覆盖管理员重置码生成、按码重置、按身份重置的完整成功链路。
func TestAdminResetHappyPath(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	database := faultDB(t)
	svc := faultService(database)

	encKey := []byte("01234567890123456789012345678901")
	hmacKey := []byte("hmac-key-for-cwtc-tests-012345678901234")

	const phone = "13812345678"
	const idCard = "110101199001011237"
	ciphertext, digest, err := ProtectIDCard(idCard, encKey, hmacKey)
	if err != nil {
		t.Fatalf("加密身份证失败: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO student(id,student_no,name,phone,id_card_hash,id_card_cipher,password_hash,agreement_versions) VALUES(1,'S00000001','样例学员',$1,$2,$3,$4,'[]')`,
		phone, digest, ciphertext, hashPassword("Password1")); err != nil {
		t.Fatalf("写入学员失败: %v", err)
	}
	// status 非 active 的学员，用于覆盖 ErrResetNotAllowed 分支。
	if _, err := database.Exec(`INSERT INTO student(id,student_no,name,phone,status,agreement_versions) VALUES(2,'S00000002','停用学员','13912345678','suspended','[]')`); err != nil {
		t.Fatalf("写入停用学员失败: %v", err)
	}

	code, expires, last4, err := svc.CreateAdminResetCode(ctx, 1, 1, now)
	if err != nil {
		t.Fatalf("生成管理员重置码失败: %v", err)
	}
	if len(code) != 8 {
		t.Fatalf("重置码应为 8 位，实际 %q", code)
	}
	if last4 != "5678" {
		t.Fatalf("手机尾号应为 5678，实际 %q", last4)
	}
	if !expires.After(now) {
		t.Fatalf("过期时间应晚于当前时间")
	}

	if err := svc.ResetPasswordByAdminCode(ctx, phone, code, "ResetPass2026!", now); err != nil {
		t.Fatalf("按管理员重置码改密失败: %v", err)
	}
	// 同一重置码不可重复使用。
	if err := svc.ResetPasswordByAdminCode(ctx, phone, code, "ResetPass2026!", now); !errors.Is(err, ErrResetCodeInvalid) {
		t.Fatalf("已消费的重置码应报 ErrResetCodeInvalid，实际 %v", err)
	}

	if _, _, _, err := svc.CreateAdminResetCode(ctx, 1, 1, now); err != nil {
		t.Fatalf("二次生成重置码失败: %v", err)
	}
	if err := svc.ResetPasswordByIdentity(ctx, phone, idCard, "IdentityPass2026", now); err != nil {
		t.Fatalf("按身份改密失败: %v", err)
	}
	// 手机号与身份证不匹配时拒绝。
	if err := svc.ResetPasswordByIdentity(ctx, phone, "110101199001011253", "IdentityPass2026", now); !errors.Is(err, ErrResetCodeInvalid) {
		t.Fatalf("身份证不匹配应报 ErrResetCodeInvalid，实际 %v", err)
	}

	// 非法入参与边界。
	if _, _, _, err := svc.CreateAdminResetCode(ctx, 0, 1, now); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("学员 ID 非法应报 ErrInvalidCredentials，实际 %v", err)
	}
	if _, _, _, err := svc.CreateAdminResetCode(ctx, 999, 1, now); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("学员不存在应报 ErrInvalidCredentials，实际 %v", err)
	}
	if _, _, _, err := svc.CreateAdminResetCode(ctx, 2, 1, now); !errors.Is(err, ErrResetNotAllowed) {
		t.Fatalf("待审学员应报 ErrResetNotAllowed，实际 %v", err)
	}
	if err := svc.ResetPasswordByAdminCode(ctx, "", code, "ResetPass2026!", now); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("空手机号应报 ErrInvalidInput，实际 %v", err)
	}
	if err := svc.ResetPasswordByIdentity(ctx, phone, "", "ResetPass2026", now); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("空身份证应报 ErrInvalidInput，实际 %v", err)
	}
	if _, err := randomResetCode(5); err == nil {
		t.Fatal("5 位重置码应被拒绝")
	}
	if _, err := randomResetCode(13); err == nil {
		t.Fatal("13 位重置码应被拒绝")
	}
	if got, err := randomResetCode(8); err != nil || len(got) != 8 {
		t.Fatalf("8 位重置码生成异常: %q %v", got, err)
	}
}
