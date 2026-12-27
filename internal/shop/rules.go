// Package shop は、出店の申込から退店までの店舗の情報を扱う。
package shop

import (
	"errors"
	"net/mail"
	"regexp"
	"unicode/utf8"

	"connectrpc.com/connect"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"

	"github.com/tsutsumi389/nakamise-seller/internal/store"
)

const (
	statusApplied   = "applied"
	statusActive    = "active"
	statusSuspended = "suspended"
	statusClosed    = "closed"
	statusRejected  = "rejected"

	maxFeeYen = 1_000_000_000
)

var (
	invoicePattern = regexp.MustCompile(`^T[0-9]{13}$`)
	phonePattern   = regexp.MustCompile(`^\+?[0-9][0-9-]{8,18}[0-9]$`)
)

func invalid(msg string) error { return connect.NewError(connect.CodeInvalidArgument, errors.New(msg)) }
func rejected(msg string) error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New(msg))
}
func notFound() error {
	return connect.NewError(connect.CodeNotFound, errors.New("店舗が見つかりません"))
}

func lengthBetween(s string, lo, hi int) bool {
	n := utf8.RuneCountInString(s)
	return lo <= n && n <= hi
}

func validateProfile(p *sellerv1.ShopProfile) error {
	switch {
	case !lengthBetween(p.GetName(), 1, 100):
		return invalid("店舗名は1から100文字です")
	case !lengthBetween(p.GetDescription(), 0, 2000):
		return invalid("店舗の説明は2000文字までです")
	case !lengthBetween(p.GetLegalName(), 1, 200):
		return invalid("販売業者の名前は1から200文字です")
	case !lengthBetween(p.GetAddress(), 1, 300):
		return invalid("住所は1から300文字です")
	case !phonePattern.MatchString(p.GetPhone()):
		return invalid("電話番号の形式が正しくありません")
	case p.GetInvoiceRegistrationNumber() != "" && !invoicePattern.MatchString(p.GetInvoiceRegistrationNumber()):
		return invalid("登録番号は T と13桁の数字です")
	}
	if a, err := mail.ParseAddress(p.GetEmail()); err != nil || a.Address != p.GetEmail() || len(p.GetEmail()) > 254 {
		return invalid("メールアドレスの形式が正しくありません")
	}
	return nil
}

func setProfile(s *store.Shop, p *sellerv1.ShopProfile) {
	s.Name, s.Description, s.LegalName = p.GetName(), p.GetDescription(), p.GetLegalName()
	s.Address, s.Phone, s.Email = p.GetAddress(), p.GetPhone(), p.GetEmail()
	s.InvoiceNumber = p.GetInvoiceRegistrationNumber()
}

func approve(s *store.Shop, rateBps int32) error {
	if err := validateRate(rateBps); err != nil {
		return err
	}
	if s.Status != statusApplied {
		return rejected("審査中の店舗だけを承認できます")
	}
	s.Status, s.CommissionRateBps = statusActive, rateBps
	return nil
}

func setRate(s *store.Shop, rateBps int32) error {
	if err := validateRate(rateBps); err != nil {
		return err
	}
	if s.Status != statusActive && s.Status != statusSuspended {
		return rejected("営業中か休止中の店舗だけ、手数料率を変えられます")
	}
	s.CommissionRateBps = rateBps
	return nil
}

func validateRate(rateBps int32) error {
	if rateBps < 0 || rateBps > 10000 {
		return invalid("手数料率は0から10000です")
	}
	return nil
}

func reject(s *store.Shop, reason string) error {
	if err := validateReason(reason); err != nil {
		return err
	}
	if s.Status != statusApplied {
		return rejected("審査中の店舗だけを不承認にできます")
	}
	s.Status, s.StatusReason = statusRejected, reason
	return nil
}

// suspend は店舗を休止する。店舗が休止した後でも、運営は運営による休止に切り替えられる。
func suspend(s *store.Shop, reason string, byStaff bool) error {
	if byStaff {
		if err := validateReason(reason); err != nil {
			return err
		}
	} else if !lengthBetween(reason, 0, 500) {
		return invalid("理由は500文字までです")
	}
	if s.Status != statusActive && !(s.Status == statusSuspended && byStaff && !s.SuspendedByStaff) {
		return rejected("営業中の店舗だけを休止できます")
	}
	s.Status, s.StatusReason, s.SuspendedByStaff = statusSuspended, reason, byStaff
	return nil
}

func resume(s *store.Shop, byStaff bool) error {
	if s.Status != statusSuspended {
		return rejected("休止中の店舗だけを再開できます")
	}
	if s.SuspendedByStaff && !byStaff {
		return rejected("運営が休止した店舗は、運営だけが再開できます")
	}
	s.Status, s.StatusReason, s.SuspendedByStaff = statusActive, "", false
	return nil
}

func closeShop(s *store.Shop) error {
	if s.Status != statusActive && s.Status != statusSuspended {
		return rejected("営業中か休止中の店舗だけを退店にできます")
	}
	s.Status, s.StatusReason, s.SuspendedByStaff = statusClosed, "", false
	return nil
}

func validateReason(reason string) error {
	if !lengthBetween(reason, 1, 500) {
		return invalid("理由は1から500文字です")
	}
	return nil
}

func setShipping(s *store.Shop, r *sellerv1.ShippingRule) error {
	if f := r.GetFlatFeeYen(); f < 0 || f > maxFeeYen {
		return invalid("送料が正しくありません")
	}
	if f := r.GetFreeThresholdYen(); f < 0 || f > maxFeeYen {
		return invalid("送料無料になる額が正しくありません")
	}
	s.FlatFeeYen, s.FreeThresholdYen = r.GetFlatFeeYen(), r.GetFreeThresholdYen()
	return nil
}
