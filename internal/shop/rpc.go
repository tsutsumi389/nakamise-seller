package shop

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
	"github.com/tsutsumi389/nakamise-service-kit/audit"
	"github.com/tsutsumi389/nakamise-service-kit/authn"
	"github.com/tsutsumi389/nakamise-service-kit/event"
	"github.com/tsutsumi389/nakamise-service-kit/postgres"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/tsutsumi389/nakamise-seller/internal/store"
)

// 運営の役割。
const (
	roleAdmin        = "admin"
	roleShopReviewer = "shop_reviewer"
)

const (
	defaultPageSize = 50
	maxPageSize     = 100
)

// Handler は SellerService の実装。
type Handler struct {
	DB     *pgxpool.Pool
	Outbox *event.Outbox
}

func (h *Handler) ApplyShop(ctx context.Context, req *connect.Request[sellerv1.ApplyShopRequest]) (*connect.Response[sellerv1.ApplyShopResponse], error) {
	if err := authn.RequireKind(ctx, authn.KindSeller); err != nil {
		return nil, err
	}
	me, _ := authn.FromContext(ctx)
	if !lengthBetween(req.Msg.GetIdempotencyKey(), 1, 100) {
		return nil, invalid("idempotency_key は1から100文字です")
	}
	p := req.Msg.GetProfile()
	if err := validateProfile(p); err != nil {
		return nil, err
	}
	var shop store.Shop
	err := postgres.InTx(ctx, h.DB, func(tx pgx.Tx) error {
		q := store.New(tx)
		n, err := q.InsertShop(ctx, store.InsertShopParams{
			ID: uuid.NewV7().String(), OwnerSubject: me.Subject, IdempotencyKey: req.Msg.GetIdempotencyKey(),
			Name: p.GetName(), Description: p.GetDescription(), LegalName: p.GetLegalName(), Address: p.GetAddress(),
			Phone: p.GetPhone(), Email: p.GetEmail(), InvoiceNumber: p.GetInvoiceRegistrationNumber(),
		})
		if err != nil {
			return err
		}
		shop, err = q.GetShopByKey(ctx, store.GetShopByKeyParams{OwnerSubject: me.Subject, IdempotencyKey: req.Msg.GetIdempotencyKey()})
		if err != nil || n == 0 {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{ShopID: shop.ID, Action: "shop.apply", Target: shop.ID})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.ApplyShopResponse{Shop: toProto(shop)}), nil
}

func (h *Handler) ListMyShops(ctx context.Context, _ *connect.Request[sellerv1.ListMyShopsRequest]) (*connect.Response[sellerv1.ListMyShopsResponse], error) {
	if err := authn.RequireKind(ctx, authn.KindSeller); err != nil {
		return nil, err
	}
	me, _ := authn.FromContext(ctx)
	rows, err := store.New(h.DB).ListShopsByOwner(ctx, me.Subject)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.ListMyShopsResponse{Shops: toProtos(rows)}), nil
}

func (h *Handler) GetShop(ctx context.Context, req *connect.Request[sellerv1.GetShopRequest]) (*connect.Response[sellerv1.GetShopResponse], error) {
	// 店舗の連絡先を含むので、他のサービスは、知らせを送るものと請求書を出すものだけに絞る。
	if authn.RequireKind(ctx, authn.KindService) == nil {
		if err := authn.RequireService(ctx, "notification", "accounting"); err != nil {
			return nil, err
		}
	} else if err := authn.RequireShop(ctx, req.Msg.GetShopId()); err != nil {
		return nil, err
	}
	s, err := h.get(ctx, req.Msg.GetShopId())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.GetShopResponse{Shop: toProto(s)}), nil
}

func (h *Handler) GetPublicShop(ctx context.Context, req *connect.Request[sellerv1.GetPublicShopRequest]) (*connect.Response[sellerv1.GetPublicShopResponse], error) {
	s, err := h.get(ctx, req.Msg.GetShopId())
	if err != nil {
		return nil, err
	}
	if s.Status != statusActive && s.Status != statusSuspended {
		return nil, notFound()
	}
	full := toProto(s)
	// 見た目は審査をせずに公開するので、休止させれば見えなくなるようにする。
	if s.Status != statusActive {
		full.Design = nil
	}
	return connect.NewResponse(&sellerv1.GetPublicShopResponse{Shop: &sellerv1.PublicShop{
		Id: s.ID, AcceptingOrders: s.Status == statusActive, Profile: full.GetProfile(), ShippingRule: full.GetShippingRule(),
		ShippingSchedule: full.GetShippingSchedule(), ShipBy: shipBy(full.GetShippingSchedule(), time.Now()),
		Design: full.GetDesign(),
	}}), nil
}

func (h *Handler) ListShops(ctx context.Context, req *connect.Request[sellerv1.ListShopsRequest]) (*connect.Response[sellerv1.ListShopsResponse], error) {
	if err := authn.RequireKind(ctx, authn.KindStaff); err != nil {
		return nil, err
	}
	after := req.Msg.GetPageToken()
	if after == "" {
		after = uuid.Nil().String()
	} else if _, err := uuid.Parse(after); err != nil {
		return nil, invalid("page_token が正しくありません")
	}
	size := req.Msg.GetPageSize()
	if size <= 0 {
		size = defaultPageSize
	}
	size = min(size, maxPageSize)
	status, ok := statusNames[req.Msg.GetStatus()]
	if !ok {
		return nil, invalid("status が正しくありません")
	}
	rows, err := store.New(h.DB).ListShops(ctx, store.ListShopsParams{Status: status, After: after, MaxRows: size + 1})
	if err != nil {
		return nil, err
	}
	res := &sellerv1.ListShopsResponse{}
	if len(rows) > int(size) {
		rows = rows[:size]
		res.NextPageToken = rows[size-1].ID
	}
	res.Shops = toProtos(rows)
	return connect.NewResponse(res), nil
}

func (h *Handler) UpdateShopProfile(ctx context.Context, req *connect.Request[sellerv1.UpdateShopProfileRequest]) (*connect.Response[sellerv1.UpdateShopProfileResponse], error) {
	if err := authn.RequireSeller(ctx, req.Msg.GetShopId()); err != nil {
		return nil, err
	}
	if err := validateProfile(req.Msg.GetProfile()); err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.update_profile", func(s *store.Shop) error {
		if err := requireOpen(s); err != nil {
			return err
		}
		setProfile(s, req.Msg.GetProfile())
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.UpdateShopProfileResponse{Shop: toProto(s)}), nil
}

func (h *Handler) SetShopDesign(ctx context.Context, req *connect.Request[sellerv1.SetShopDesignRequest]) (*connect.Response[sellerv1.SetShopDesignResponse], error) {
	if err := authn.RequireSeller(ctx, req.Msg.GetShopId()); err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.set_design", func(s *store.Shop) error {
		if err := requireOpen(s); err != nil {
			return err
		}
		return setDesign(s, req.Msg.GetDesign())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.SetShopDesignResponse{Shop: toProto(s)}), nil
}

func (h *Handler) SetShippingRule(ctx context.Context, req *connect.Request[sellerv1.SetShippingRuleRequest]) (*connect.Response[sellerv1.SetShippingRuleResponse], error) {
	if err := authn.RequireSeller(ctx, req.Msg.GetShopId()); err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.set_shipping_rule", func(s *store.Shop) error {
		if err := requireOpen(s); err != nil {
			return err
		}
		return setShipping(s, req.Msg.GetShippingRule())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.SetShippingRuleResponse{Shop: toProto(s)}), nil
}

func (h *Handler) SetShippingSchedule(ctx context.Context, req *connect.Request[sellerv1.SetShippingScheduleRequest]) (*connect.Response[sellerv1.SetShippingScheduleResponse], error) {
	if err := authn.RequireSeller(ctx, req.Msg.GetShopId()); err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.set_shipping_schedule", func(s *store.Shop) error {
		if err := requireOpen(s); err != nil {
			return err
		}
		return setSchedule(s, req.Msg.GetShippingSchedule())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.SetShippingScheduleResponse{Shop: toProto(s)}), nil
}

func (h *Handler) SuspendShop(ctx context.Context, req *connect.Request[sellerv1.SuspendShopRequest]) (*connect.Response[sellerv1.SuspendShopResponse], error) {
	byStaff, err := shopOrReviewer(ctx, req.Msg.GetShopId())
	if err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.suspend", func(s *store.Shop) error {
		return suspend(s, req.Msg.GetReason(), byStaff)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.SuspendShopResponse{Shop: toProto(s)}), nil
}

func (h *Handler) ResumeShop(ctx context.Context, req *connect.Request[sellerv1.ResumeShopRequest]) (*connect.Response[sellerv1.ResumeShopResponse], error) {
	byStaff, err := shopOrReviewer(ctx, req.Msg.GetShopId())
	if err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.resume", func(s *store.Shop) error { return resume(s, byStaff) })
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.ResumeShopResponse{Shop: toProto(s)}), nil
}

func (h *Handler) CloseShop(ctx context.Context, req *connect.Request[sellerv1.CloseShopRequest]) (*connect.Response[sellerv1.CloseShopResponse], error) {
	if _, err := shopOrReviewer(ctx, req.Msg.GetShopId()); err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.close", closeShop)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.CloseShopResponse{Shop: toProto(s)}), nil
}

func (h *Handler) ApproveShop(ctx context.Context, req *connect.Request[sellerv1.ApproveShopRequest]) (*connect.Response[sellerv1.ApproveShopResponse], error) {
	if err := authn.RequireStaffRole(ctx, roleShopReviewer, roleAdmin); err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.approve", func(s *store.Shop) error {
		return approve(s, req.Msg.GetCommissionRateBps())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.ApproveShopResponse{Shop: toProto(s)}), nil
}

func (h *Handler) RejectShop(ctx context.Context, req *connect.Request[sellerv1.RejectShopRequest]) (*connect.Response[sellerv1.RejectShopResponse], error) {
	if err := authn.RequireStaffRole(ctx, roleShopReviewer, roleAdmin); err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.reject", func(s *store.Shop) error { return reject(s, req.Msg.GetReason()) })
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.RejectShopResponse{Shop: toProto(s)}), nil
}

func (h *Handler) SetCommissionRate(ctx context.Context, req *connect.Request[sellerv1.SetCommissionRateRequest]) (*connect.Response[sellerv1.SetCommissionRateResponse], error) {
	if err := authn.RequireStaffRole(ctx, roleShopReviewer, roleAdmin); err != nil {
		return nil, err
	}
	s, err := h.update(ctx, req.Msg.GetShopId(), "shop.set_commission_rate", func(s *store.Shop) error {
		return setRate(s, req.Msg.GetCommissionRateBps())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sellerv1.SetCommissionRateResponse{Shop: toProto(s)}), nil
}

// shopOrReviewer は、店舗の関係者か、審査の役割を持つ運営だけを通す。
func shopOrReviewer(ctx context.Context, shopID string) (byStaff bool, err error) {
	if p, _ := authn.FromContext(ctx); p.Kind == authn.KindStaff {
		return true, authn.RequireStaffRole(ctx, roleShopReviewer, roleAdmin)
	}
	return false, authn.RequireSeller(ctx, shopID)
}

func requireOpen(s *store.Shop) error {
	if s.Status == statusClosed || s.Status == statusRejected {
		return rejected("退店か不承認の店舗は変更できません")
	}
	return nil
}

func (h *Handler) get(ctx context.Context, id string) (store.Shop, error) {
	if _, err := uuid.Parse(id); err != nil {
		return store.Shop{}, notFound()
	}
	s, err := store.New(h.DB).GetShop(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, notFound()
	}
	return s, err
}

// update は店舗を占有して change を適用し、イベントと操作の記録を同じトランザクションで残す。
func (h *Handler) update(ctx context.Context, id, action string, change func(*store.Shop) error) (store.Shop, error) {
	var s store.Shop
	if _, err := uuid.Parse(id); err != nil {
		return s, notFound()
	}
	err := postgres.InTx(ctx, h.DB, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		if s, err = q.LockShop(ctx, id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return notFound()
			}
			return err
		}
		before, rateBefore, nameBefore := s.Status, s.CommissionRateBps, s.Name
		if err := change(&s); err != nil {
			return err
		}
		s, err = q.UpdateShop(ctx, store.UpdateShopParams{
			ID: s.ID, Status: s.Status, StatusReason: s.StatusReason, SuspendedByStaff: s.SuspendedByStaff,
			CommissionRateBps: s.CommissionRateBps, Name: s.Name, Description: s.Description, LegalName: s.LegalName,
			Address: s.Address, Phone: s.Phone, Email: s.Email, InvoiceNumber: s.InvoiceNumber,
			FlatFeeYen: s.FlatFeeYen, FreeThresholdYen: s.FreeThresholdYen, RegionalFees: s.RegionalFees,
			LeadDays: s.LeadDays, ClosedWeekdays: s.ClosedWeekdays, ClosedPeriods: s.ClosedPeriods,
			Design: s.Design,
		})
		if err != nil {
			return err
		}
		if e := statusEvent(before, s); e != nil {
			if err := h.Outbox.Add(ctx, tx, s.ID, time.Now(), e); err != nil {
				return err
			}
		}
		if s.Name != nameBefore && before != statusApplied {
			if err := h.Outbox.Add(ctx, tx, s.ID, time.Now(), &sellerv1.ShopRenamed{Revision: s.Revision, Name: s.Name}); err != nil {
				return err
			}
		}
		if (before == statusApplied && s.Status == statusActive) || rateBefore != s.CommissionRateBps {
			if err := h.announceRate(ctx, tx, s, time.Now()); err != nil {
				return err
			}
		}
		// 氏名や連絡先は記録に残さない。
		return audit.Record(ctx, tx, audit.Entry{ShopID: s.ID, Action: action, Target: s.ID, Detail: map[string]any{
			"status_before": before, "status_after": s.Status, "reason": s.StatusReason,
			"commission_rate_bps": s.CommissionRateBps, "flat_fee_yen": s.FlatFeeYen, "free_threshold_yen": s.FreeThresholdYen,
			"regional_fees": json.RawMessage(s.RegionalFees), "lead_days": s.LeadDays, "closed_weekdays": s.ClosedWeekdays, "closed_periods": json.RawMessage(s.ClosedPeriods),
		}})
	})
	return s, err
}

func (h *Handler) announceRate(ctx context.Context, tx pgx.Tx, s store.Shop, effective time.Time) error {
	if err := store.New(tx).MarkRateAnnounced(ctx, s.ID); err != nil {
		return err
	}
	return h.Outbox.Add(ctx, tx, s.ID, time.Now(), &sellerv1.CommissionRateSet{CommissionRateBps: s.CommissionRateBps, EffectiveAt: timestamppb.New(effective)})
}

// AnnounceRates は、手数料率のイベントができる前に承認した店舗の率を知らせる。起動のときに1回動かす。
func (h *Handler) AnnounceRates(ctx context.Context) error {
	err := postgres.InTx(ctx, h.DB, func(tx pgx.Tx) error {
		rows, err := store.New(tx).LockUnannouncedShops(ctx)
		if err != nil {
			return err
		}
		for _, s := range rows {
			// それまで率を変える手段はなかったので、最初から同じ率だった。
			if err := h.announceRate(ctx, tx, s, s.CreatedAt); err != nil {
				return err
			}
		}
		return nil
	})
	if ctx.Err() != nil { // 終了の途中。次の起動で知らせる
		return nil
	}
	return err
}

// statusEvent は、状態の変化に合うイベントを返す。知らせる必要がなければ nil を返す。
func statusEvent(before string, s store.Shop) proto.Message {
	if before == s.Status {
		return nil
	}
	switch {
	case s.Status == statusActive && before == statusApplied:
		return &sellerv1.ShopApproved{Revision: s.Revision, Name: s.Name, OwnerSubject: s.OwnerSubject}
	case s.Status == statusActive:
		return &sellerv1.ShopResumed{Revision: s.Revision}
	case s.Status == statusSuspended:
		return &sellerv1.ShopSuspended{Revision: s.Revision}
	case s.Status == statusClosed:
		return &sellerv1.ShopClosed{Revision: s.Revision}
	}
	return nil
}

var statusNames = map[sellerv1.ShopStatus]string{
	sellerv1.ShopStatus_SHOP_STATUS_UNSPECIFIED: "",
	sellerv1.ShopStatus_SHOP_STATUS_APPLIED:     statusApplied,
	sellerv1.ShopStatus_SHOP_STATUS_ACTIVE:      statusActive,
	sellerv1.ShopStatus_SHOP_STATUS_SUSPENDED:   statusSuspended,
	sellerv1.ShopStatus_SHOP_STATUS_CLOSED:      statusClosed,
	sellerv1.ShopStatus_SHOP_STATUS_REJECTED:    statusRejected,
}

func toProto(s store.Shop) *sellerv1.Shop {
	var status sellerv1.ShopStatus
	for k, v := range statusNames {
		if v == s.Status {
			status = k
		}
	}
	return &sellerv1.Shop{
		Id: s.ID, Status: status, StatusReason: s.StatusReason, CommissionRateBps: s.CommissionRateBps,
		Profile: &sellerv1.ShopProfile{
			Name: s.Name, Description: s.Description, LegalName: s.LegalName, Address: s.Address,
			Phone: s.Phone, Email: s.Email, InvoiceRegistrationNumber: s.InvoiceNumber,
		},
		ShippingRule: ruleOf(s), ShippingSchedule: scheduleOf(s), Design: designOf(s), CreatedAt: timestamppb.New(s.CreatedAt),
	}
}

func toProtos(rows []store.Shop) []*sellerv1.Shop {
	res := make([]*sellerv1.Shop, len(rows))
	for i, s := range rows {
		res[i] = toProto(s)
	}
	return res
}
