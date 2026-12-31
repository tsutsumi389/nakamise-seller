package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1/sellerv1connect"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	"github.com/tsutsumi389/nakamise-service-kit/authn"
	"github.com/tsutsumi389/nakamise-service-kit/event"
	"github.com/tsutsumi389/nakamise-service-kit/testkit"
	"google.golang.org/protobuf/proto"

	"github.com/tsutsumi389/nakamise-seller/db"
	"github.com/tsutsumi389/nakamise-seller/internal/shop"
)

type env struct {
	t   *testing.T
	app *app.App
	url string
}

func (e env) as(p authn.Principal) sellerv1connect.SellerServiceClient {
	return sellerv1connect.NewSellerServiceClient(http.DefaultClient, e.url, testkit.As(p))
}

func (e env) owner(shops ...string) sellerv1connect.SellerServiceClient {
	return e.as(authn.Principal{Subject: "owner", Kind: authn.KindSeller, ShopIDs: shops})
}

func (e env) reviewer() sellerv1connect.SellerServiceClient {
	return e.as(authn.Principal{Subject: "staff", Kind: authn.KindStaff, Roles: []string{"shop_reviewer"}})
}

func start(t *testing.T) env {
	a, url := testkit.Serve(t, db.Migrations(), setup)
	return env{t, a, url}
}

func profile() *sellerv1.ShopProfile {
	return &sellerv1.ShopProfile{
		Name: "うつわ屋", LegalName: "見本株式会社", Address: "東京都台東区1-1", Phone: "03-0000-0000",
		Email: "shop@example.com", InvoiceRegistrationNumber: "T1234567890123",
	}
}

func (e env) apply(key string) *sellerv1.Shop {
	e.t.Helper()
	res, err := e.owner().ApplyShop(e.t.Context(), connect.NewRequest(&sellerv1.ApplyShopRequest{Profile: profile(), IdempotencyKey: key}))
	if err != nil {
		e.t.Fatal(err)
	}
	return res.Msg.GetShop()
}

func (e env) approved() string {
	e.t.Helper()
	id := e.apply("k").GetId()
	if _, err := e.reviewer().ApproveShop(e.t.Context(), connect.NewRequest(&sellerv1.ApproveShopRequest{ShopId: id, CommissionRateBps: 1000})); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func wantCode(t *testing.T, what string, err error, want connect.Code) {
	t.Helper()
	if err == nil || connect.CodeOf(err) != want {
		t.Fatalf("%s: got %v, want %v", what, err, want)
	}
}

func (e env) events() string {
	e.t.Helper()
	var s string
	if err := e.app.DB.QueryRow(e.t.Context(), `SELECT coalesce(string_agg(split_part(subject, '.', 6), ',' ORDER BY seq), '') FROM kit.outbox`).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func TestApplyAndApprove(t *testing.T) {
	e := start(t)
	ctx := t.Context()
	shop := e.apply("k1")
	if shop.GetStatus() != sellerv1.ShopStatus_SHOP_STATUS_APPLIED {
		t.Fatalf("got %v", shop)
	}
	if again := e.apply("k1"); again.GetId() != shop.GetId() {
		t.Fatal("送り直しで別の店舗ができました")
	}
	mine, err := e.owner().ListMyShops(ctx, connect.NewRequest(&sellerv1.ListMyShopsRequest{}))
	if err != nil || len(mine.Msg.GetShops()) != 1 {
		t.Fatalf("got %v %v", mine, err)
	}
	other := e.as(authn.Principal{Subject: "other", Kind: authn.KindSeller})
	if res, err := other.ListMyShops(ctx, connect.NewRequest(&sellerv1.ListMyShopsRequest{})); err != nil || len(res.Msg.GetShops()) != 0 {
		t.Fatalf("他人の店舗が見えます: %v %v", res, err)
	}

	// 審査中はお客さまに見せない。
	member := e.as(authn.Principal{Subject: "m", Kind: authn.KindMember})
	public := func() (*connect.Response[sellerv1.GetPublicShopResponse], error) {
		return member.GetPublicShop(ctx, connect.NewRequest(&sellerv1.GetPublicShopRequest{ShopId: shop.GetId()}))
	}
	_, err = public()
	wantCode(t, "審査中の公開情報", err, connect.CodeNotFound)

	approve := connect.NewRequest(&sellerv1.ApproveShopRequest{ShopId: shop.GetId(), CommissionRateBps: 1000})
	_, err = e.owner(shop.GetId()).ApproveShop(ctx, approve)
	wantCode(t, "自分で承認", err, connect.CodePermissionDenied)
	_, err = e.as(authn.Principal{Subject: "s", Kind: authn.KindStaff, Roles: []string{"support"}}).ApproveShop(ctx, approve)
	wantCode(t, "役割のない運営が承認", err, connect.CodePermissionDenied)
	res, err := e.reviewer().ApproveShop(ctx, approve)
	if err != nil || res.Msg.GetShop().GetStatus() != sellerv1.ShopStatus_SHOP_STATUS_ACTIVE || res.Msg.GetShop().GetCommissionRateBps() != 1000 {
		t.Fatalf("got %v %v", res, err)
	}
	_, err = e.reviewer().ApproveShop(ctx, approve)
	wantCode(t, "二重の承認", err, connect.CodeFailedPrecondition)

	if res, err := public(); err != nil || !res.Msg.GetShop().GetAcceptingOrders() || res.Msg.GetShop().GetProfile().GetName() != "うつわ屋" {
		t.Fatalf("got %v %v", res, err)
	}
	if got := e.events(); got != "ShopApproved,CommissionRateSet" {
		t.Fatalf("got %q", got)
	}
}

func TestReject(t *testing.T) {
	e := start(t)
	id := e.apply("k").GetId()
	_, err := e.reviewer().RejectShop(t.Context(), connect.NewRequest(&sellerv1.RejectShopRequest{ShopId: id}))
	wantCode(t, "理由なし", err, connect.CodeInvalidArgument)
	res, err := e.reviewer().RejectShop(t.Context(), connect.NewRequest(&sellerv1.RejectShopRequest{ShopId: id, Reason: "書類の不備"}))
	if err != nil || res.Msg.GetShop().GetStatusReason() != "書類の不備" {
		t.Fatalf("got %v %v", res, err)
	}
	_, err = e.owner(id).UpdateShopProfile(t.Context(), connect.NewRequest(&sellerv1.UpdateShopProfileRequest{ShopId: id, Profile: profile()}))
	wantCode(t, "不承認の店舗の変更", err, connect.CodeFailedPrecondition)
}

func TestSuspendResumeClose(t *testing.T) {
	e := start(t)
	ctx, id := t.Context(), e.approved()
	owner, staff := e.owner(id), e.reviewer()
	suspend := func(c sellerv1connect.SellerServiceClient, reason string) error {
		_, err := c.SuspendShop(ctx, connect.NewRequest(&sellerv1.SuspendShopRequest{ShopId: id, Reason: reason}))
		return err
	}
	resume := func(c sellerv1connect.SellerServiceClient) error {
		_, err := c.ResumeShop(ctx, connect.NewRequest(&sellerv1.ResumeShopRequest{ShopId: id}))
		return err
	}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ok(suspend(owner, ""))
	ok(resume(owner))
	ok(suspend(owner, "夏季休業"))
	ok(suspend(staff, "規約違反")) // 店舗の休止を、運営の休止に切り替える
	wantCode(t, "運営の休止を店舗が再開", resume(owner), connect.CodeFailedPrecondition)
	ok(resume(staff))
	wantCode(t, "他のサービスによる休止", suspend(e.as(authn.Principal{Subject: "order", Kind: authn.KindService}), "x"), connect.CodePermissionDenied)

	_, err := owner.CloseShop(ctx, connect.NewRequest(&sellerv1.CloseShopRequest{ShopId: id}))
	ok(err)
	wantCode(t, "退店後の再開", resume(staff), connect.CodeFailedPrecondition)
	if got, want := e.events(), "ShopApproved,CommissionRateSet,ShopSuspended,ShopResumed,ShopSuspended,ShopResumed,ShopClosed"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestShippingRuleAndOtherShop(t *testing.T) {
	e := start(t)
	ctx, id := t.Context(), e.approved()
	set := func(c sellerv1connect.SellerServiceClient, fee int64) error {
		_, err := c.SetShippingRule(ctx, connect.NewRequest(&sellerv1.SetShippingRuleRequest{ShopId: id, ShippingRule: &sellerv1.ShippingRule{FlatFeeYen: fee, FreeThresholdYen: 5000}}))
		return err
	}
	if err := set(e.owner(id), 600); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "負の送料", set(e.owner(id), -1), connect.CodeInvalidArgument)
	got, err := e.as(authn.Principal{Subject: "notification", Kind: authn.KindService}).GetShop(ctx, connect.NewRequest(&sellerv1.GetShopRequest{ShopId: id}))
	if err != nil || got.Msg.GetShop().GetShippingRule().GetFlatFeeYen() != 600 {
		t.Fatalf("got %v %v", got, err)
	}

	other := e.as(authn.Principal{Subject: "other", Kind: authn.KindSeller, ShopIDs: []string{"another"}})
	wantCode(t, "他店舗の送料", set(other, 0), connect.CodePermissionDenied)
	wantCode(t, "運営による送料の変更", set(e.reviewer(), 0), connect.CodePermissionDenied)
	_, err = other.GetShop(ctx, connect.NewRequest(&sellerv1.GetShopRequest{ShopId: id}))
	wantCode(t, "他店舗の契約", err, connect.CodePermissionDenied)
	_, err = e.as(authn.Principal{Subject: "search", Kind: authn.KindService}).GetShop(ctx, connect.NewRequest(&sellerv1.GetShopRequest{ShopId: id}))
	wantCode(t, "使わないサービス", err, connect.CodePermissionDenied)
	_, err = other.UpdateShopProfile(ctx, connect.NewRequest(&sellerv1.UpdateShopProfileRequest{ShopId: id, Profile: profile()}))
	wantCode(t, "他店舗の情報", err, connect.CodePermissionDenied)
	_, err = other.CloseShop(ctx, connect.NewRequest(&sellerv1.CloseShopRequest{ShopId: id}))
	wantCode(t, "他店舗の退店", err, connect.CodePermissionDenied)
}

// 地域ごとの送料と、発送までの日数を決めると、お客さまに見せる情報に入る。
func TestRegionalFeesAndSchedule(t *testing.T) {
	e := start(t)
	ctx, id := t.Context(), e.approved()
	owner := e.owner(id)
	public := func() *sellerv1.PublicShop {
		t.Helper()
		r, err := e.as(authn.Principal{Subject: "g", Kind: authn.KindGuest}).GetPublicShop(ctx, connect.NewRequest(&sellerv1.GetPublicShopRequest{ShopId: id}))
		if err != nil {
			t.Fatal(err)
		}
		return r.Msg.GetShop()
	}
	if got := public(); got.GetShipBy() != "" || got.GetShippingSchedule().GetLeadDays() != 0 {
		t.Fatalf("決める前: got %v", got)
	}

	fees := func(list ...*sellerv1.RegionalFee) error {
		_, err := owner.SetShippingRule(ctx, connect.NewRequest(&sellerv1.SetShippingRuleRequest{ShopId: id, ShippingRule: &sellerv1.ShippingRule{FlatFeeYen: 800, RegionalFees: list}}))
		return err
	}
	hokkaido := &sellerv1.RegionalFee{Prefecture: "北海道", FeeYen: 1500}
	wantCode(t, "知らない都道府県", fees(&sellerv1.RegionalFee{Prefecture: "北海", FeeYen: 1}), connect.CodeInvalidArgument)
	wantCode(t, "同じ都道府県", fees(hokkaido, hokkaido), connect.CodeInvalidArgument)
	wantCode(t, "負の送料", fees(&sellerv1.RegionalFee{Prefecture: "沖縄県", FeeYen: -1}), connect.CodeInvalidArgument)
	if err := fees(hokkaido); err != nil {
		t.Fatal(err)
	}

	schedule := func(c sellerv1connect.SellerServiceClient, s *sellerv1.ShippingSchedule) error {
		_, err := c.SetShippingSchedule(ctx, connect.NewRequest(&sellerv1.SetShippingScheduleRequest{ShopId: id, ShippingSchedule: s}))
		return err
	}
	period := func(first, last string) *sellerv1.ShippingSchedule {
		return &sellerv1.ShippingSchedule{LeadDays: 1, ClosedPeriods: []*sellerv1.ClosedPeriod{{FirstDate: first, LastDate: last}}}
	}
	for what, s := range map[string]*sellerv1.ShippingSchedule{
		"長すぎる日数": {LeadDays: 91},
		"知らない曜日": {ClosedWeekdays: []int32{7}},
		"すべての曜日": {ClosedWeekdays: []int32{0, 1, 2, 3, 4, 5, 6}},
		"逆の期間":   period("2027-01-03", "2027-01-01"),
		"ない日付":   period("2027-02-30", "2027-03-01"),
		"長すぎる期間": period("2027-01-01", "2028-06-01"),
	} {
		wantCode(t, what, schedule(owner, s), connect.CodeInvalidArgument)
	}
	wantCode(t, "運営による変更", schedule(e.reviewer(), period("2027-01-01", "2027-01-03")), connect.CodePermissionDenied)
	s := period("2027-01-01", "2027-01-03")
	s.ClosedWeekdays = []int32{6, 0, 6}
	if err := schedule(owner, s); err != nil {
		t.Fatal(err)
	}
	got := public()
	if got.GetShipBy() == "" || len(got.GetShippingSchedule().GetClosedWeekdays()) != 2 || got.GetShippingSchedule().GetClosedPeriods()[0].GetLastDate() != "2027-01-03" ||
		got.GetShippingRule().GetRegionalFees()[0].GetFeeYen() != 1500 {
		t.Fatalf("got %v", got)
	}
}

// 店舗のページの見た目は、持ち主だけが変えられ、お客さまに見せる情報に入る。
func TestDesign(t *testing.T) {
	e := start(t)
	ctx, id := t.Context(), e.approved()
	set := func(c sellerv1connect.SellerServiceClient, d *sellerv1.ShopDesign) error {
		_, err := c.SetShopDesign(ctx, connect.NewRequest(&sellerv1.SetShopDesignRequest{ShopId: id, Design: d}))
		return err
	}
	public := func() *sellerv1.ShopDesign {
		t.Helper()
		r, err := e.as(authn.Principal{Subject: "g", Kind: authn.KindGuest}).GetPublicShop(ctx, connect.NewRequest(&sellerv1.GetPublicShopRequest{ShopId: id}))
		if err != nil {
			t.Fatal(err)
		}
		return r.Msg.GetShop().GetDesign()
	}
	if got := public(); !proto.Equal(got, &sellerv1.ShopDesign{}) {
		t.Fatalf("決める前: got %v", got)
	}

	const product = "0197b3a0-0000-7000-8000-000000000001"
	section := func(s *sellerv1.ShopSection) *sellerv1.ShopDesign {
		return &sellerv1.ShopDesign{Sections: []*sellerv1.ShopSection{s}}
	}
	for what, d := range map[string]*sellerv1.ShopDesign{
		"https でないロゴ": {LogoUrl: "http://example.com/a.png"},
		"URLでない画像":    {CoverImageUrl: "javascript:alert(1)"},
		"色でない値":       {Color: "red;background:url(x)"},
		"長い言葉":        {Tagline: strings.Repeat("あ", 61)},
		"長いお知らせ":      {Announcement: strings.Repeat("あ", 201)},
		"知らない形":       {CoverLayout: 99},
		"多い段":         {Sections: slices.Repeat([]*sellerv1.ShopSection{{Text: "文"}}, 9)},
		"見出しだけの段":     section(&sellerv1.ShopSection{Heading: "見出し"}),
		"商品でないID":     section(&sellerv1.ShopSection{ProductIds: []string{"x"}}),
		"同じ商品":        section(&sellerv1.ShopSection{ProductIds: []string{product, product}}),
	} {
		wantCode(t, what, set(e.owner(id), d), connect.CodeInvalidArgument)
	}
	want := &sellerv1.ShopDesign{
		LogoUrl: "https://example.com/logo.png", CoverImageUrl: "https://example.com/cover.jpg", Tagline: "毎日のうつわ", Color: "#2f4b6e",
		CoverLayout: sellerv1.CoverLayout_COVER_LAYOUT_WIDE, HeadingFont: sellerv1.HeadingFont_HEADING_FONT_MINCHO,
		ProductLayout: sellerv1.ProductLayout_PRODUCT_LAYOUT_LARGE, Announcement: "年始は5日から発送します。",
		Sections: []*sellerv1.ShopSection{{Heading: "店主のおすすめ", ProductIds: []string{product}}, {Text: "窯の話"}},
	}
	wantCode(t, "運営による変更", set(e.reviewer(), want), connect.CodePermissionDenied)
	wantCode(t, "他店舗による変更", set(e.owner("another"), want), connect.CodePermissionDenied)
	if err := set(e.owner(id), want); err != nil {
		t.Fatal(err)
	}
	// ほかの設定を変えても、見た目は残る。
	if _, err := e.owner(id).UpdateShopProfile(ctx, connect.NewRequest(&sellerv1.UpdateShopProfileRequest{ShopId: id, Profile: profile()})); err != nil {
		t.Fatal(err)
	}
	if got := public(); !proto.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
	// 休止中は見せない。直すことはでき、再開すると、直したものが見える。
	if _, err := e.reviewer().SuspendShop(ctx, connect.NewRequest(&sellerv1.SuspendShopRequest{ShopId: id, Reason: "写真の確認"})); err != nil {
		t.Fatal(err)
	}
	want.Tagline = "直した言葉"
	if err := set(e.owner(id), want); err != nil {
		t.Fatal(err)
	}
	if got := public(); got != nil {
		t.Fatalf("休止中に見えます: %v", got)
	}
	if _, err := e.reviewer().ResumeShop(ctx, connect.NewRequest(&sellerv1.ResumeShopRequest{ShopId: id})); err != nil {
		t.Fatal(err)
	}
	if got := public(); !proto.Equal(got, want) {
		t.Fatalf("再開の後: got %v", got)
	}
	if err := set(e.owner(id), nil); err != nil || !proto.Equal(public(), &sellerv1.ShopDesign{}) {
		t.Fatalf("空に戻せません: %v", err)
	}
}

// 名前が変わったときだけ、ほかのサービスに知らせる。
func TestRename(t *testing.T) {
	e := start(t)
	id := e.approved()
	before := e.events()
	for _, name := range []string{"新しい名前", "新しい名前"} {
		p := profile()
		p.Name = name
		if _, err := e.owner(id).UpdateShopProfile(t.Context(), connect.NewRequest(&sellerv1.UpdateShopProfileRequest{ShopId: id, Profile: p})); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.events(); got != before+",ShopRenamed" {
		t.Fatalf("got %s", got)
	}
}

func TestProfileValidation(t *testing.T) {
	e := start(t)
	for name, change := range map[string]func(*sellerv1.ShopProfile){
		"店舗名なし":    func(p *sellerv1.ShopProfile) { p.Name = "" },
		"長い店舗名":    func(p *sellerv1.ShopProfile) { p.Name = strings.Repeat("あ", 101) },
		"電話番号":     func(p *sellerv1.ShopProfile) { p.Phone = "abc" },
		"メール":      func(p *sellerv1.ShopProfile) { p.Email = "名前 <a@example.com>" },
		"登録番号の桁不足": func(p *sellerv1.ShopProfile) { p.InvoiceRegistrationNumber = "T123" },
	} {
		p := proto.CloneOf(profile())
		change(p)
		_, err := e.owner().ApplyShop(t.Context(), connect.NewRequest(&sellerv1.ApplyShopRequest{Profile: p, IdempotencyKey: name}))
		wantCode(t, name, err, connect.CodeInvalidArgument)
	}
}

func TestListShops(t *testing.T) {
	e := start(t)
	for _, k := range []string{"1", "2", "3"} {
		e.apply(k)
	}
	_, err := e.owner().ListShops(t.Context(), connect.NewRequest(&sellerv1.ListShopsRequest{}))
	wantCode(t, "出店者による一覧", err, connect.CodePermissionDenied)
	seen, token := 0, ""
	for {
		res, err := e.reviewer().ListShops(t.Context(), connect.NewRequest(&sellerv1.ListShopsRequest{Status: sellerv1.ShopStatus_SHOP_STATUS_APPLIED, PageSize: 2, PageToken: token}))
		if err != nil {
			t.Fatal(err)
		}
		seen += len(res.Msg.GetShops())
		if token = res.Msg.GetNextPageToken(); token == "" {
			break
		}
	}
	if seen != 3 {
		t.Fatalf("got %d件", seen)
	}
}

func TestCommissionRate(t *testing.T) {
	e := start(t)
	ctx := t.Context()
	id := e.approved()
	set := func(c sellerv1connect.SellerServiceClient, bps int32) error {
		_, err := c.SetCommissionRate(ctx, connect.NewRequest(&sellerv1.SetCommissionRateRequest{ShopId: id, CommissionRateBps: bps}))
		return err
	}
	wantCode(t, "店舗が変える", set(e.owner(id), 0), connect.CodePermissionDenied)
	wantCode(t, "範囲の外", set(e.reviewer(), 10001), connect.CodeInvalidArgument)
	for range 2 { // 同じ率にしても、イベントは増えない
		if err := set(e.reviewer(), 800); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.events(); got != "ShopApproved,CommissionRateSet,CommissionRateSet" {
		t.Fatalf("got %q", got)
	}

	// 率を知らせていない店舗は、起動のときに1回だけ知らせる。
	if _, err := e.app.DB.Exec(ctx, `UPDATE shops SET rate_announced = false`); err != nil {
		t.Fatal(err)
	}
	h := &shop.Handler{DB: e.app.DB, Outbox: event.NewOutbox("seller")}
	for range 2 {
		if err := h.AnnounceRates(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.events(); got != "ShopApproved,CommissionRateSet,CommissionRateSet,CommissionRateSet" {
		t.Fatalf("got %q", got)
	}
}
