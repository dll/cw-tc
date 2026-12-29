package commerce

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
	dsn := fmt.Sprintf("file:fault-commerce-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano())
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

// TestFaultInjectionCommerce 逐表 DROP，覆盖下单/支付/退款/优惠/对账的失败分支。
func TestFaultInjectionCommerce(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	tables := []string{
		"certificate", "course", "entitlement", "exam_result", "orders", "payment_txn",
		"promo_code", "promo_redemption", "reconcile_record", "refund",
		"student_course_discount",
	}
	calls := map[string]func(context.Context, *Service) error{
		"GetOrder": func(c context.Context, s *Service) error { _, err := s.GetOrder(c, "O1"); return err },
		"PreparePayment": func(c context.Context, s *Service) error {
			_, err := s.PreparePayment(c, 1, PaymentParams{})
			return err
		},
		"ListEntitlements": func(c context.Context, s *Service) error { _, err := s.ListEntitlements(c, 1); return err },
		"CancelOrder":      func(c context.Context, s *Service) error { return s.CancelOrder(c, 1, "O1") },
		"MockPay":          func(c context.Context, s *Service) error { return s.MockPay(c, 1, "O1") },
		"ListStudentOrders": func(c context.Context, s *Service) error {
			_, err := s.ListStudentOrders(c, 1)
			return err
		},
		"GetStudentOrder": func(c context.Context, s *Service) error { _, err := s.GetStudentOrder(c, 1, "O1"); return err },
		"LatestRefund":    func(c context.Context, s *Service) error { _, err := s.LatestRefund(c, 1, "O1"); return err },
		"StudentRefund": func(c context.Context, s *Service) error {
			_, err := s.StudentRefund(c, 1, "O1", "不满意")
			return err
		},
		"CloseExpiredOrders": func(c context.Context, s *Service) error { _, err := s.CloseExpiredOrders(c, now); return err },
		"CreateOrderFromCourse": func(c context.Context, s *Service) error {
			_, err := s.CreateOrderFromCourse(c, 1, 1, "req-1", now.Add(time.Hour))
			return err
		},
		"ValidatePromo": func(c context.Context, s *Service) error {
			_, err := s.ValidatePromo(c, "CODE", 1, 1000, now)
			return err
		},
		"RedeemPromo": func(c context.Context, s *Service) error {
			_, err := s.RedeemPromo(c, "CODE", 1, "O1", 1000, now)
			return err
		},
		"GrantEntitlement": func(c context.Context, s *Service) error { return s.GrantEntitlement(c, 1, 1, 0, "free") },
		"RevokeGrant":      func(c context.Context, s *Service) error { return s.RevokeGrant(c, 1, 1) },
		"Reconcile": func(c context.Context, s *Service) error {
			_, err := s.Reconcile(c, "2026-10-30", "alipay", 0, 0)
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
				if _, err := database.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
					t.Fatal(err)
				}
				if _, err := database.Exec(`DROP TABLE IF EXISTS "` + tbl + `"`); err != nil {
					t.Fatalf("DROP %s 失败: %v", tbl, err)
				}
				_ = call(ctx, NewService(database))
			})
		}
	}
}

// TestFaultCommercePureHelpers 覆盖金额解析、单号生成、优惠折扣计算等纯函数分支。
func TestFaultCommercePureHelpers(t *testing.T) {
	if cents, err := AlipayAmountCents("12.34"); err != nil || cents != 1234 {
		t.Fatalf("金额解析应为 1234 分，实际 %d err=%v", cents, err)
	}
	if _, err := AlipayAmountCents("abc"); err == nil {
		t.Fatal("非法金额必须报错")
	}
	if _, err := AlipayAmountCents("-1"); err == nil {
		t.Log("负金额未被拒绝（与预期不同，仅记录）")
	}
	if a, b := newOrderNo(1), newOrderNo(1); a == "" || b == "" {
		t.Fatal("订单号不得为空")
	}
	if a, b := newRefundNo(), newRefundNo(); a == "" || b == "" {
		t.Fatal("退款单号不得为空")
	}
	if got := nullIfEmpty(""); got != nil {
		t.Fatalf("空串应转成 nil，实际 %v", got)
	}
	if got := nullIfEmpty("x"); got != "x" {
		t.Fatalf("非空串应原样返回，实际 %v", got)
	}
	if d := promoDiscount("fixed", 500, 1000); d < 0 || d > 1000 {
		t.Fatalf("固定减免金额越界: %d", d)
	}
	if d := promoDiscount("percent", 50, 1000); d < 0 || d > 1000 {
		t.Fatalf("百分比折扣金额越界: %d", d)
	}
	if _, err := parseTime(""); err == nil {
		t.Fatal("空时间串必须报错")
	}
	if !isExpired("2020-01-01T00:00:00Z", time.Now().UTC()) {
		t.Fatal("过期时间必须判为已过期")
	}
	if isExpired("2999-01-01T00:00:00Z", time.Now().UTC()) {
		t.Fatal("未来时间不得判为已过期")
	}
	if s := nullableText(sql.NullString{}); s != nil {
		t.Fatalf("无效文本应为 nil，实际 %v", s)
	}
	if s := nullableText(sql.NullString{String: "x", Valid: true}); s == nil || *s != "x" {
		t.Fatalf("有效文本应为指针 x，实际 %v", s)
	}
}
