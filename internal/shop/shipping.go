package shop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"

	"github.com/tsutsumi389/nakamise-seller/internal/store"
)

const (
	maxLeadDays      = 90
	maxClosedPeriods = 30
	maxClosedDays    = 366 // 1つの期間の長さ
)

var (
	jst         = time.FixedZone("JST", 9*60*60)
	prefectures = strings.Fields(`北海道 青森県 岩手県 宮城県 秋田県 山形県 福島県 茨城県 栃木県 群馬県 埼玉県 千葉県 東京都 神奈川県
		新潟県 富山県 石川県 福井県 山梨県 長野県 岐阜県 静岡県 愛知県 三重県 滋賀県 京都府 大阪府 兵庫県 奈良県 和歌山県
		鳥取県 島根県 岡山県 広島県 山口県 徳島県 香川県 愛媛県 高知県 福岡県 佐賀県 長崎県 熊本県 大分県 宮崎県 鹿児島県 沖縄県`)
)

// DBに入れる形。
type (
	closedPeriod struct {
		First string `json:"first"`
		Last  string `json:"last"`
	}
	regionalFee struct {
		Prefecture string `json:"prefecture"`
		FeeYen     int64  `json:"fee_yen"`
	}
)

func setShipping(s *store.Shop, r *sellerv1.ShippingRule) error {
	if f := r.GetFlatFeeYen(); f < 0 || f > maxFeeYen {
		return invalid("送料が正しくありません")
	}
	if f := r.GetFreeThresholdYen(); f < 0 || f > maxFeeYen {
		return invalid("送料無料になる額が正しくありません")
	}
	fees, seen := []regionalFee{}, map[string]bool{}
	for _, f := range r.GetRegionalFees() {
		if !slices.Contains(prefectures, f.GetPrefecture()) || seen[f.GetPrefecture()] {
			return invalid("送料を決める都道府県が正しくありません")
		}
		if f.GetFeeYen() < 0 || f.GetFeeYen() > maxFeeYen {
			return invalid(f.GetPrefecture() + "の送料が正しくありません")
		}
		seen[f.GetPrefecture()] = true
		fees = append(fees, regionalFee{f.GetPrefecture(), f.GetFeeYen()})
	}
	b, err := json.Marshal(fees)
	if err != nil {
		return err
	}
	s.FlatFeeYen, s.FreeThresholdYen, s.RegionalFees = r.GetFlatFeeYen(), r.GetFreeThresholdYen(), b
	return nil
}

func setSchedule(s *store.Shop, sc *sellerv1.ShippingSchedule) error {
	if d := sc.GetLeadDays(); d < 0 || d > maxLeadDays {
		return invalid("発送までの日数は1から90です")
	}
	weekdays := slices.Compact(slices.Sorted(slices.Values(sc.GetClosedWeekdays())))
	if len(weekdays) > 0 && (weekdays[0] < 0 || weekdays[len(weekdays)-1] > 6) {
		return invalid("休業する曜日が正しくありません")
	}
	if len(weekdays) == 7 {
		return invalid("すべての曜日を休業日にはできません。しばらく休むときは、営業を休止してください")
	}
	if len(sc.GetClosedPeriods()) > maxClosedPeriods {
		return invalid(fmt.Sprintf("休む期間は%d件までです", maxClosedPeriods))
	}
	periods := []closedPeriod{}
	for _, p := range sc.GetClosedPeriods() {
		first, err1 := time.Parse(time.DateOnly, p.GetFirstDate())
		last, err2 := time.Parse(time.DateOnly, p.GetLastDate())
		if err1 != nil || err2 != nil || last.Before(first) {
			return invalid("休む期間の日付が正しくありません")
		}
		if last.Sub(first) >= maxClosedDays*24*time.Hour {
			return invalid("1つの休む期間は1年までです。しばらく休むときは、営業を休止してください")
		}
		periods = append(periods, closedPeriod{p.GetFirstDate(), p.GetLastDate()})
	}
	slices.SortFunc(periods, func(a, b closedPeriod) int { return strings.Compare(a.First, b.First) })
	b, err := json.Marshal(periods)
	if err != nil {
		return err
	}
	s.LeadDays, s.ClosedWeekdays, s.ClosedPeriods = sc.GetLeadDays(), append([]int32{}, weekdays...), b
	return nil
}

// shipBy は、now に受けた注文を発送する期限を返す。日数を約束していなければ空。
// 注文の翌日から数え、休業日は数えない。
func shipBy(sc *sellerv1.ShippingSchedule, now time.Time) string {
	if sc.GetLeadDays() == 0 {
		return ""
	}
	day, left := now.In(jst), sc.GetLeadDays()
	// 休む期間は件数と長さに上限があるので、必ず終わる。
	for left > 0 {
		day = day.AddDate(0, 0, 1)
		if !closed(sc, day) {
			left--
		}
	}
	return day.Format(time.DateOnly)
}

func closed(sc *sellerv1.ShippingSchedule, day time.Time) bool {
	if slices.Contains(sc.GetClosedWeekdays(), int32(day.Weekday())) {
		return true
	}
	date := day.Format(time.DateOnly) // この形は、文字の順が日付の順になる
	return slices.ContainsFunc(sc.GetClosedPeriods(), func(p *sellerv1.ClosedPeriod) bool { return p.GetFirstDate() <= date && date <= p.GetLastDate() })
}

func ruleOf(s store.Shop) *sellerv1.ShippingRule {
	res := &sellerv1.ShippingRule{FlatFeeYen: s.FlatFeeYen, FreeThresholdYen: s.FreeThresholdYen}
	for _, f := range decode[regionalFee](s.RegionalFees) {
		res.RegionalFees = append(res.RegionalFees, &sellerv1.RegionalFee{Prefecture: f.Prefecture, FeeYen: f.FeeYen})
	}
	return res
}

func scheduleOf(s store.Shop) *sellerv1.ShippingSchedule {
	res := &sellerv1.ShippingSchedule{LeadDays: s.LeadDays, ClosedWeekdays: s.ClosedWeekdays}
	for _, p := range decode[closedPeriod](s.ClosedPeriods) {
		res.ClosedPeriods = append(res.ClosedPeriods, &sellerv1.ClosedPeriod{FirstDate: p.First, LastDate: p.Last})
	}
	return res
}

// decode は、このサービスが確かめて入れた値を読む。
func decode[T any](b []byte) (list []T) {
	if err := json.Unmarshal(b, &list); err != nil {
		panic(fmt.Errorf("shops の JSON が壊れています: %w", err))
	}
	return list
}
