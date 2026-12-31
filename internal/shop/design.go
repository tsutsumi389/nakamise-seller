package shop

import (
	"fmt"
	"net/url"
	"regexp"
	"uuid"

	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/tsutsumi389/nakamise-seller/internal/store"
)

const (
	maxSections        = 8
	maxSectionProducts = 12
)

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func setDesign(s *store.Shop, d *sellerv1.ShopDesign) error {
	if err := validateDesign(d); err != nil {
		return err
	}
	if d == nil {
		d = &sellerv1.ShopDesign{}
	}
	b, err := protojson.Marshal(d)
	if err != nil {
		return err
	}
	s.Design = b
	return nil
}

func validateDesign(d *sellerv1.ShopDesign) error {
	switch {
	case !imageOrEmpty(d.GetLogoUrl()):
		return invalid("ロゴは https のURLで指定してください")
	case !imageOrEmpty(d.GetCoverImageUrl()):
		return invalid("メインの画像は https のURLで指定してください")
	case !lengthBetween(d.GetTagline(), 0, 60):
		return invalid("店舗名に添える言葉は60文字までです")
	case d.GetColor() != "" && !colorPattern.MatchString(d.GetColor()):
		return invalid("色は #1a2b3c の形で指定してください")
	case !defined(d.GetCoverLayout()) || !defined(d.GetHeadingFont()) || !defined(d.GetProductLayout()):
		return invalid("見た目の選択肢が正しくありません")
	case !lengthBetween(d.GetAnnouncement(), 0, 200):
		return invalid("お知らせは200文字までです")
	case len(d.GetSections()) > maxSections:
		return invalid(fmt.Sprintf("段は%d個までです", maxSections))
	}
	for i, s := range d.GetSections() {
		if err := validateSection(s); err != "" {
			return invalid(fmt.Sprintf("段%d: %s", i+1, err))
		}
	}
	return nil
}

func validateSection(s *sellerv1.ShopSection) string {
	switch {
	case !lengthBetween(s.GetHeading(), 0, 60):
		return "見出しは60文字までです"
	case !lengthBetween(s.GetText(), 0, 1000):
		return "文は1000文字までです"
	case !imageOrEmpty(s.GetImageUrl()):
		return "画像は https のURLで指定してください"
	case len(s.GetProductIds()) > maxSectionProducts:
		return fmt.Sprintf("商品は%d点までです", maxSectionProducts)
	case s.GetText() == "" && s.GetImageUrl() == "" && len(s.GetProductIds()) == 0:
		return "文、画像、商品のどれかを入れてください"
	}
	seen := map[string]bool{}
	for _, id := range s.GetProductIds() {
		// この店舗の商品かどうかは、見せるときに画面が確かめる。
		if _, err := uuid.Parse(id); err != nil {
			return "商品のIDが正しくありません"
		}
		if seen[id] {
			return "同じ商品が2回入っています"
		}
		seen[id] = true
	}
	return ""
}

func imageOrEmpty(s string) bool {
	if s == "" {
		return true
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && len(s) <= 2000
}

func defined(e protoreflect.Enum) bool {
	return e.Descriptor().Values().ByNumber(e.Number()) != nil
}

// designOf は、このサービスが確かめて入れた値を読む。
func designOf(s store.Shop) *sellerv1.ShopDesign {
	d := &sellerv1.ShopDesign{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(s.Design, d); err != nil {
		panic(fmt.Errorf("shops の design が壊れています: %w", err))
	}
	return d
}
