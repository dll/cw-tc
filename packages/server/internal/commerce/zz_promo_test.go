package commerce

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestPromoLifecycle 覆盖优惠码创建、校验、核销、额度与时效边界的成功链路。
func TestPromoLifecycle(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	database := faultDB(t)
	svc := NewService(database)

	from := now.Add(-time.Hour)
	to := now.Add(24 * time.Hour)

	// 创建：kind 非法、金额为 0、每人上限缺省。
	if err := svc.CreatePromo(ctx, PromoInput{Code: "BAD", Kind: "unknown", Value: 100, ValidFrom: from, ValidTo: to}); !errors.Is(err, ErrPromoInvalid) {
		t.Fatalf("非法 kind 应报 ErrPromoInvalid，实际 %v", err)
	}
	if err := svc.CreatePromo(ctx, PromoInput{Code: "ZERO", Kind: "amount_off", Value: 0, ValidFrom: from, ValidTo: to}); !errors.Is(err, ErrPromoInvalid) {
		t.Fatalf("金额为 0 应报 ErrPromoInvalid，实际 %v", err)
	}
	// TotalLimit=-1 表示不限，PerStudentLimit 缺省自动补 1。
	if err := svc.CreatePromo(ctx, PromoInput{Code: "NEW100", Kind: "amount_off", Value: 1000, TotalLimit: -1, ValidFrom: from, ValidTo: to}); err != nil {
		t.Fatalf("创建优惠码失败: %v", err)
	}
	if err := svc.CreatePromo(ctx, PromoInput{Code: "ONCE", Kind: "percent_off", Value: 850, TotalLimit: 1, PerStudentLimit: 1, ValidFrom: from, ValidTo: to}); err != nil {
		t.Fatalf("创建优惠码失败: %v", err)
	}
	if err := svc.CreatePromo(ctx, PromoInput{Code: "OLD", Kind: "amount_off", Value: 500, TotalLimit: 10, PerStudentLimit: 10, ValidFrom: now.Add(-48 * time.Hour), ValidTo: now.Add(-24 * time.Hour)}); err != nil {
		t.Fatalf("创建过期优惠码失败: %v", err)
	}
	if _, err := database.Exec(`UPDATE promo_code SET status='disabled' WHERE code='OLD'`); err != nil {
		t.Fatal(err)
	}

	// 校验：不存在、空码、非法学员。
	if _, err := svc.ValidatePromo(ctx, "NOPE", 1, 9900, now); !errors.Is(err, ErrPromoInvalid) {
		t.Fatalf("不存在的优惠码应报 ErrPromoInvalid，实际 %v", err)
	}
	if _, err := svc.ValidatePromo(ctx, "  ", 1, 9900, now); !errors.Is(err, ErrPromoInvalid) {
		t.Fatalf("空优惠码应报 ErrPromoInvalid，实际 %v", err)
	}
	if _, err := svc.ValidatePromo(ctx, "NEW100", 0, 9900, now); !errors.Is(err, ErrPromoInvalid) {
		t.Fatalf("学员非法应报 ErrPromoInvalid，实际 %v", err)
	}
	discount, err := svc.ValidatePromo(ctx, " NEW100 ", 1, 9900, now)
	if err != nil {
		t.Fatalf("校验固定减免失败: %v", err)
	}
	if discount != 1000 {
		t.Fatalf("固定减免应为 1000 分，实际 %d", discount)
	}
	if got, err := svc.ValidatePromo(ctx, "ONCE", 1, 9900, now); err != nil || got != 1485 {
		t.Fatalf("850 千分比折扣应为 1485 分，实际 %d / %v", got, err)
	}

	// 核销：成功 → 幂等 → 单人上限 → 总量用尽。
	got, err := svc.RedeemPromo(ctx, "NEW100", 1, "ORD-1", 9900, now)
	if err != nil || got != 1000 {
		t.Fatalf("核销失败: %d / %v", got, err)
	}
	if again, err := svc.RedeemPromo(ctx, "NEW100", 1, "ORD-1", 9900, now); err != nil || again != got {
		t.Fatalf("同单重复核销应幂等: %d / %v", again, err)
	}
	if _, err := svc.RedeemPromo(ctx, "ONCE", 1, "ORD-2", 9900, now); err != nil {
		t.Fatalf("核销 ONCE 失败: %v", err)
	}
	if _, err := svc.RedeemPromo(ctx, "ONCE", 1, "ORD-3", 9900, now); !errors.Is(err, ErrPromoStudentLimit) && !errors.Is(err, ErrPromoExhausted) {
		t.Fatalf("超额核销应报 StudentLimit 或 Exhausted，实际 %v", err)
	}
	if _, err := svc.RedeemPromo(ctx, "OLD", 1, "ORD-4", 9900, now); !errors.Is(err, ErrPromoInvalid) {
		t.Fatalf("停用/过期优惠码应报 ErrPromoInvalid，实际 %v", err)
	}
	if _, err := svc.RedeemPromo(ctx, "NEW100", 0, "ORD-5", 9900, now); !errors.Is(err, ErrPromoInvalid) {
		t.Fatalf("学员非法应报 ErrPromoInvalid，实际 %v", err)
	}

	// 纯函数边界：减免不得超过订单金额。
	if promoDiscount("amount_off", 5000, 3000) != 3000 {
		t.Fatal("固定减免不得超过订单金额")
	}
	if promoDiscount("amount_off", 500, 3000) != 500 {
		t.Fatal("固定减免计算错误")
	}
	if promoDiscount("percent_off", 1000, 3000) != 0 {
		t.Fatal("1000 千分比应等价于全免")
	}
	if promoDiscount("mystery", 1, 3000) != 0 {
		t.Fatal("未知类型折扣应为 0")
	}
}
