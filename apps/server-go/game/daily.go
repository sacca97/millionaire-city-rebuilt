package game

import (
	"math"
	"strings"
	"time"

	"mcity/jsn"
	"mcity/rules"
	"mcity/save"
	"mcity/store"
)

const dailyRewardMs = 86_400_000.0

// dailyGroup is the reward group of a streak day.
func dailyGroup(day float64) float64 {
	if d := math.Mod(day-1, 5); d > 0 && d < 5 {
		return d + 1
	}
	return 1
}

// pickDailyReward draws a reward sku of the day's group by its chances ("" when none).
func (s *Service) pickDailyReward(day float64) string {
	var group []rules.Attrs
	total := 0.0
	for _, d := range s.dailyRewards {
		if d.Num("group") == dailyGroup(day) && d["date"] == "" {
			group = append(group, d)
			total += d.Num("chances")
		}
	}
	roll := math.Trunc(total * s.random())
	sum := 0.0
	for _, d := range group {
		chances := d.Num("chances")
		if roll >= sum && roll < sum+chances {
			return d["sku"]
		}
		sum += chances
	}
	return ""
}

// refreshDailyRewards prepares a due reward. Over two days late resets the streak. As in the original, the advanced
// count is only answered (answerCount, "" when nothing is due); the claim stores it.
func (s *Service) refreshDailyRewards(doc *jsn.Object, now int64) (changed, reset bool, answerCount string) {
	diff := float64(now) - jsn.OrZero(doc.Num("dailyRewardsLastGivenDate", 0))
	if !(diff > dailyRewardMs) {
		return false, false, ""
	}
	count := 0.0
	if diff > 2*dailyRewardMs {
		doc.Set("dailyRewardsCount", "0")
		doc.Set("dailyRewardsLastGiven", "")
		reset, answerCount = true, "1"
	} else {
		count = jsn.OrZero(doc.Num("dailyRewardsCount", 0)) + 1
		answerCount = num(count)
	}
	doc.Set("dailyRewardsNextRewardId", s.pickDailyReward(count))
	return true, reset, answerCount
}

// dailyReward is the first definition of a sku, nil when unknown.
func (s *Service) dailyReward(sku string) rules.Attrs {
	for _, d := range s.dailyRewards {
		if v, ok := d["sku"]; ok && v == sku {
			return d
		}
	}
	return nil
}

// claimAllowed requires a due reward and a sku of the claimed day's group.
func (s *Service) claimAllowed(doc *jsn.Object, sku string, now int64) bool {
	diff := float64(now) - jsn.OrZero(doc.Num("dailyRewardsLastGivenDate", 0))
	if !(diff > dailyRewardMs) {
		return false
	}
	day := 1.0
	if !(diff > 2*dailyRewardMs) {
		day = jsn.OrZero(doc.Num("dailyRewardsCount", 0)) + 1
	}
	def := s.dailyReward(sku)
	return def != nil && def.Num("group") == dailyGroup(day)
}

// giveDailyReward counts the claim, dates it local 00:10 today and keeps the last 5 skus.
func giveDailyReward(doc *jsn.Object, sku string, now int64) {
	y, m, d := time.UnixMilli(now).In(time.Local).Date()
	doc.Set("dailyRewardsLastGivenDate", num(float64(time.Date(y, m, d, 0, 10, 0, 0, time.Local).UnixMilli())))
	given := doc.Str("dailyRewardsLastGiven") + sku + ","
	if strings.Count(given, ",") >= 6 {
		_, given, _ = strings.Cut(given, ",")
	}
	doc.Set("dailyRewardsLastGiven", given)
	doc.Set("dailyRewardsCount", num(jsn.OrZero(doc.Num("dailyRewardsCount", 0))+1))
}

func (s *Service) dailyRewardsInfo(user int64, _ string, _ any) []reply {
	doc := s.get(user, store.DailyBonus)
	changed, _, count := s.refreshDailyRewards(doc, s.now())
	if changed {
		s.put(user, store.DailyBonus, doc)
	}
	if count != "" {
		doc.Set("dailyRewardsCount", count)
	}
	return one(save.ForClient(doc))
}

// updateDailyReward refuses a claim that is not due, without bumping the sync.
func (s *Service) updateDailyReward(user int64, _ string, dat any) []reply {
	payload := jsn.AsObject(dat)
	sku := payload.StrOr("sku", "")
	doc := s.get(user, store.DailyBonus)
	if !s.claimAllowed(doc, sku, s.now()) {
		return one(status("false"))
	}
	giveDailyReward(doc, sku, s.now())
	s.put(user, store.DailyBonus, doc)

	universe := s.get(user, store.Universe)
	security := jsn.AsObject(payload.Get("security"))
	def := s.dailyReward(sku)
	if profile := save.Profile(universe); profile != nil {
		if hasSecuritySnapshot(security) {
			applySecurityFallback(profile, security)
			s.put(user, store.Universe, universe)
		} else if def != nil {
			bonus, ok := def["bonusValue"]
			if !ok {
				bonus = "0"
			}
			if value := jsn.ParseNumber(bonus); jsn.Finite(value) {
				switch def["bonusType"] {
				case "exp":
					addToProfile(profile, "exp", value)
				case "cash":
					addToProfile(profile, "DCCash", value)
				case "item":
				default:
					addToProfile(profile, "DCCoins", value)
				}
				s.put(user, store.Universe, universe)
			}
		}
	}
	if item := nonEmptyString(security, "item"); item != "" && item != "null" {
		storage := s.get(user, store.Storage)
		adjustStorage(storage, item, 1)
		s.put(user, store.Storage, storage)
	}
	s.bumpSync(user)
	return one(dat)
}
