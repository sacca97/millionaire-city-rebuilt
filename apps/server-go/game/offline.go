package game

import (
	"math"
	"slices"
	"strings"

	"mcity/jsn"
	"mcity/save"
	"mcity/store"
)

// ---- timed services ----

type serviceDef struct {
	durationMs, extraMs, priceCoins, priceCash, offerCoins, offerCash, expiredMs, maxUses float64
}

// serviceDefinition is the contract-th definition (in file order) with this sku.
func (s *Service) serviceDefinition(sku string, contract float64) (serviceDef, bool) {
	n := 0.0
	for _, d := range s.serviceDefs {
		if v, ok := d["sku"]; !ok || v != sku {
			continue
		}
		if n != contract {
			n++
			continue
		}
		f := func(key string) float64 {
			if v := d.Num(key); jsn.Finite(v) {
				return v
			}
			return 0
		}
		return serviceDef{
			durationMs: math.Trunc(f("timeDuration") * 3_600_000), extraMs: math.Trunc(f("timeExtra") * 60_000),
			priceCoins: f("priceCoins"), priceCash: f("priceCash"), offerCoins: f("offerPriceCoins"), offerCash: f("offerPriceCash"),
			expiredMs: math.Trunc(f("timeExpired") * 3_600_000), maxUses: f("timeExpiredMax"),
		}, true
	}
	return serviceDef{}, false
}

func (s *Service) purchaseService(profile *jsn.Object, sku string, contract float64, now int64) bool {
	def, ok := s.serviceDefinition(sku, contract)
	if !ok {
		return false
	}
	profile.Set(sku+"TimeOver", num(float64(now)+def.durationMs))
	if def.expiredMs > 0 {
		uses := finiteOr0(profile, sku+"_3UsesCount")
		if uses < def.maxUses {
			uses++
		}
		profile.Set(sku+"_3TimeOver", num(float64(now)+def.expiredMs))
		profile.Set(sku+"_3UsesCount", num(uses))
	}
	return true
}

// projectServiceTimes adds the <sku>TimeLeft the client reads and drops finished TimeOver attributes.
func projectServiceTimes(profile *jsn.Object, now int64) (removed bool) {
	for _, key := range profile.Keys() {
		sku, ok := strings.CutSuffix(key, "TimeOver")
		over := jsn.ToNumber(profile.Get(key))
		if !ok || !jsn.Finite(over) {
			continue
		}
		left := math.Max(0, over-float64(now))
		if left == 0 {
			removed = profile.Delete(key)
		}
		profile.Set(sku+"TimeLeft", num(left))
	}
	return removed
}

func (s *Service) servicePresentationShown(profile *jsn.Object, sku string) bool {
	if _, ok := s.serviceDefinition(sku, 0); !ok {
		return false
	}
	profile.Set(sku+"PresentationShown", "1")
	return true
}

// ---- unlocked items, storage, gifts ----

func addUnlockedItem(doc *jsn.Object, sku string) bool {
	items := doc.Children("unlockedList")
	if slices.ContainsFunc(items.Items, func(v any) bool { return jsn.AsObject(v).Str("sku") == sku }) {
		return false
	}
	items.Push(save.Element("item", nil, "sku", sku))
	return true
}

func adjustStorage(doc *jsn.Object, sku string, delta float64) bool {
	items := doc.Children("storageList")
	i := slices.IndexFunc(items.Items, func(v any) bool { return jsn.AsObject(v).Str("sku") == sku })
	if i < 0 && delta < 0 {
		return false
	}
	next := delta
	if i >= 0 {
		next += finiteOr0(jsn.AsObject(items.Items[i]), "amount")
	}
	switch {
	case next <= 0 && i < 0:
		return false
	case next <= 0:
		items.Remove(i)
	case i < 0:
		items.Push(save.Element("item", nil, "sku", sku, "amount", num(next)))
	default:
		jsn.AsObject(items.Items[i]).Set("amount", num(next))
	}
	return true
}

// acceleratorStorage maps the gift sku of a rentAccelerator payload to its storage sku and percentage.
func (s *Service) acceleratorStorage(gift string) (sku string, percent float64, ok bool) {
	for _, d := range s.giftDefs {
		if d["sku"] == gift && d["action"] == "rentAccelerator" {
			if sku, ok = d["giftType"]; !ok {
				sku = "undefined"
			}
			if percent = d.Num("value"); !jsn.Finite(percent) {
				percent = 0
			}
			return sku, percent, true
		}
	}
	return "", 0, false
}

func (s *Service) newsFeedReward(sku string) (exp, coins, cash float64) {
	d := s.newsFeeds[sku]
	amount := jsn.OrZero(jsn.ParseNumber(d["rewardAmount"]))
	switch d["rewardType"] {
	case "Exp":
		exp = amount
	case "DCCoins":
		coins = amount
	case "DCCash":
		cash = amount
	}
	return
}

// OfflinePayment grants a gold package for free (there is no payment service offline) and returns the gold awarded.
func (s *Service) OfflinePayment(user int64, payment *jsn.Object) (awarded float64, err error) {
	defer catch(&err)
	reward := s.rules.GoldPackages[jsn.Trim(payment.Str("sku"))]
	total := reward.Gold + reward.FreeGold
	if strings.ToLower(jsn.Trim(payment.Str("type"))) != "gold" || total <= 0 {
		return 0, nil
	}
	universe := s.get(user, store.Universe)
	profile := save.Profile(universe)
	if profile == nil {
		return 0, nil
	}
	cash, paid, value := finiteOr0(profile, "DCCash"), finiteOr0(profile, "DCCashPaid"), finiteOr0(profile, "companyValue")
	profile.Set("DCCash", num(cash+total))
	profile.Set("DCCashPaid", num(paid+reward.Gold))
	profile.Set("companyValue", num(value+total*s.rules.CashToCoins))
	s.put(user, store.Universe, universe)
	return total, nil
}
