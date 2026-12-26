package game

import (
	"math"
	"slices"

	"mcity/jsn"
)

// The SecurityNormal snapshot of a command reports, per profile value, the value after it ("Now") and the change ("Gain").
type securityField struct{ key, now, gain string }

var securityFields = []securityField{
	{"exp", "expNow", "expGain"},
	{"DCCoins", "coinsNow", "coinsGain"},
	{"DCCash", "cashNow", "cashGain"},
	{"companyValue", "compValueNow", "compValueGain"},
}

func hasSecuritySnapshot(security *jsn.Object) bool {
	return slices.ContainsFunc(securityFields, func(f securityField) bool {
		return jsn.Finite(security.Num(f.now, math.NaN())) || jsn.Finite(security.Num(f.gain, math.NaN()))
	})
}

// eachSecurityField calls apply for every value of the profile with the reported now and gain (NaN when absent).
func eachSecurityField(profile, security *jsn.Object, apply func(key string, current, now, gain float64)) {
	if profile == nil || security == nil {
		return
	}
	for _, f := range securityFields {
		apply(f.key, profile.Num(f.key, 0), security.Num(f.now, math.NaN()), security.Num(f.gain, math.NaN()))
	}
}

// applySecurity is used by update_money: exp, coins and cash accumulate the reported gain (the client's "Now" is often
// stale, which would lose a spend), company value takes the reported "Now". Coins and cash stay at 0 or above.
func applySecurity(profile, security *jsn.Object) {
	eachSecurityField(profile, security, func(key string, current, now, gain float64) {
		switch {
		case key != "companyValue" && jsn.Finite(gain) && jsn.Finite(current):
			if gain != 0 {
				next := current + gain
				// A spend the saved balance cannot cover (stale client, repeated command) stops at 0.
				if (key == "DCCoins" || key == "DCCash") && next <= 0 {
					next = 0
				}
				profile.Set(key, num(next))
			}
		case jsn.Finite(now):
			profile.Set(key, num(now))
		case jsn.Finite(gain) && gain != 0 && jsn.Finite(current):
			profile.Set(key, num(current+gain))
		}
	})
}

// applySecurityFallback is used by the other commands: like applySecurity, but without the floor at 0.
func applySecurityFallback(profile, security *jsn.Object) {
	eachSecurityField(profile, security, func(key string, current, now, gain float64) {
		switch {
		case !jsn.Finite(current):
		case key != "companyValue" && jsn.Finite(gain):
			if gain != 0 {
				profile.Set(key, num(current+gain))
			}
		case key == "companyValue" && jsn.Finite(now):
			profile.Set(key, num(now))
		case jsn.Finite(gain) && gain > 0 && (!jsn.Finite(now) || now <= current):
			profile.Set(key, num(current+gain))
		case jsn.Finite(now):
			profile.Set(key, num(now))
		case jsn.Finite(gain) && gain != 0:
			profile.Set(key, num(current+gain))
		}
	})
}

// applySecurityGains applies only the positive gains.
func applySecurityGains(profile, security *jsn.Object) {
	eachSecurityField(profile, security, func(key string, current, now, gain float64) {
		if !jsn.Finite(gain) || gain <= 0 || !jsn.Finite(current) {
			return
		}
		if jsn.Finite(now) && now > current {
			profile.Set(key, num(now))
		} else {
			profile.Set(key, num(current+gain))
		}
	})
}

// reconcilePurchase keeps cash, paid cash and company value consistent after a gold purchase.
func (s *Service) reconcilePurchase(profile, payload *jsn.Object, previousCash, previousPaid float64, hadSnapshot bool) {
	if payload.Str("action") != "buyGold" {
		return
	}
	reward, ok := s.rules.GoldPackages[jsn.Trim(payload.Str("sku"))]
	cash, paid, value := profile.Num("DCCash", 0), profile.Num("DCCashPaid", 0), profile.Num("companyValue", 0)
	if !ok || !jsn.Finite(cash) || !jsn.Finite(paid) || !jsn.Finite(value) {
		return
	}
	if cash > previousCash {
		if paid <= previousPaid {
			profile.Set("DCCashPaid", num(previousPaid+reward.Gold))
		}
		return
	}
	if hadSnapshot || paid > previousPaid {
		return
	}
	awarded := reward.Gold + reward.FreeGold
	profile.Set("DCCash", num(previousCash+awarded))
	profile.Set("DCCashPaid", num(previousPaid+reward.Gold))
	profile.Set("companyValue", num(value+awarded*s.rules.CashToCoins))
}

func addToProfile(profile *jsn.Object, key string, delta float64) {
	if jsn.Finite(delta) && delta != 0 {
		profile.Set(key, num(finiteOr0(profile, key)+delta))
	}
}
