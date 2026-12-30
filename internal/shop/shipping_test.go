package shop

import (
	"testing"
	"time"

	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
)

func TestShipBy(t *testing.T) {
	weekend := []int32{0, 6}
	newYear := []*sellerv1.ClosedPeriod{{FirstDate: "2026-12-30", LastDate: "2027-01-04"}}
	for _, c := range []struct {
		name string
		s    *sellerv1.ShippingSchedule
		now  string
		want string
	}{
		{"約束しない", &sellerv1.ShippingSchedule{ClosedWeekdays: weekend}, "2026-12-01T12:00:00+09:00", ""},
		{"翌日", &sellerv1.ShippingSchedule{LeadDays: 1}, "2026-12-01T12:00:00+09:00", "2026-12-02"},
		{"日本時間で日付が変わる", &sellerv1.ShippingSchedule{LeadDays: 1}, "2026-12-01T15:00:00Z", "2026-12-03"},
		{"週末を数えない", &sellerv1.ShippingSchedule{LeadDays: 2, ClosedWeekdays: weekend}, "2026-12-04T12:00:00+09:00", "2026-12-08"},
		{"休む期間を数えない", &sellerv1.ShippingSchedule{LeadDays: 3, ClosedWeekdays: weekend, ClosedPeriods: newYear}, "2026-12-28T12:00:00+09:00", "2027-01-06"},
	} {
		now, err := time.Parse(time.RFC3339, c.now)
		if err != nil {
			t.Fatal(err)
		}
		if got := shipBy(c.s, now); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
