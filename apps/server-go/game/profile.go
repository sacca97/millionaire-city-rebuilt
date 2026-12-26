package game

import (
	"math"
	"strings"

	"mcity/jsn"
	"mcity/rules"
	"mcity/save"
	"mcity/store"
)

// Profile attributes that update_profile only copies, with the value used when the payload has none.
var copiedProfileValues = map[string]struct{ key, def string }{
	"first_invest":      {"firstInvest", "0"},
	"firstPartner":      {"firstPartner", "0"},
	"firstVisit":        {"firstVisit", "0"},
	"newToolRev":        {"newToolRev", "0"},
	"fourMillions":      {"fourMillions", "0"},
	"million_news_feed": {"millionNewsFeed", "1"},
}

func (s *Service) updateProfile(user int64, payload *jsn.Object) []reply {
	universe := s.get(user, store.Universe)
	profile := save.Profile(universe)
	if profile == nil {
		return nil
	}
	normalize := false
	setCity := func(name string) {
		profile.Set("cityNameCodes", save.EncodeCodes(name))
		normalize = true
	}
	// keep leaves the stored value (or def) when the payload has none.
	keep := func(key, def string) { profile.Set(key, payload.StrOr("value", profile.StrOr(key, def))) }

	switch action := payload.Str("action"); action {
	case "city_name_codes":
		name := save.CleanText(save.DecodeCodes(payload.StrOr("value", profile.StrOr("cityNameCodes", ""))))
		if name != "" {
			profile.Set("cityname", name)
		}
		setCity(name)
	case "city_name":
		name := save.CleanText(payload.StrOr("value", profile.StrOr("cityname", save.DefaultCityName)))
		profile.Set("cityname", name)
		setCity(name)
	case "boss_genre":
		genre := "0"
		if jsn.Trim(payload.StrOr("value", "0")) == "1" {
			genre = "1"
		}
		profile.Set("bossGenre", genre)
	case "gameConfig":
		config := s.get(user, store.GameConfig)
		for _, key := range []string{"music", "sound", "quality"} {
			if v, ok := payload.Get(key).(string); ok {
				config.Set(key, v)
			}
		}
		s.put(user, store.GameConfig, config)
	case "tutorial_completed":
		profile.Set("tutorialEnd", "1")
		normalize = true
	case "firstMission":
		profile.Set("firstMission", payload.StrOr("value", "0"))
		normalize = true
	case "checkmail":
		parse := func(o *jsn.Object, key string) float64 {
			v := o.Num(key, 0)
			if !jsn.Finite(v) {
				return 0
			}
			return min(max(math.Trunc(v), 0), 2)
		}
		profile.Set("checkmail", num(max(parse(profile, "checkmail"), parse(payload, "value"))))
	case "ranking":
		keep("ranking", "-1")
	case "planeSku":
		keep("planeSku", "plain")
	case "newItemsRev", "newItemsRevDone": // the 0.501 client sends the latter
		profile.Set("newItemsRev", newItemsRev(s.rules))
	case "service":
		s.servicePresentationShown(profile, payload.StrOr("value", ""))
	case "flag":
		applyProfileFlag(profile, payload.Str("name"), payload.Str("value"))
	case "restart_tutorial": // not in the original: opt-in replay of the tutorial
		check(s.store.RestartTutorial(user))
		return nil
	default:
		if c, ok := copiedProfileValues[action]; ok {
			profile.Set(c.key, payload.StrOr("value", c.def))
		}
	}

	if normalize {
		save.NormalizeCompletedTutorial(s.rules, universe, s.now())
	}
	if name, ok := payload.Get("userName").(string); ok {
		save.Profile(universe).Set("userName", save.CleanText(name))
	}
	s.put(user, store.Universe, universe)
	return nil
}

func newItemsRev(r *rules.Rules) string {
	if v, ok := r.Settings["newItemsRev"]; ok {
		return v
	}
	return "1"
}

// applyProfileFlag sets name:value in the comma separated flags, in the original's exact format.
func applyProfileFlag(profile *jsn.Object, name, value string) bool {
	var out strings.Builder
	found := false
	for _, part := range strings.Split(profile.Str("flags"), ",") {
		if part == "" {
			continue
		}
		if !found && (strings.HasPrefix(part, name+":") || part == name) {
			part, found = name+":"+value, true
		}
		out.WriteString(part + ",")
	}
	if !found {
		out.WriteString(name + ":" + value) // no trailing comma, as in the original
	}
	return profile.Update("flags", out.String())
}

// Payload keys of update_money that overwrite a profile value.
var moneyKeys = map[string]string{
	"money": "DCCoins", "coins": "DCCoins", "DCCoins": "DCCoins",
	"gold": "DCCash", "cash": "DCCash", "DCCash": "DCCash",
	"paidCash": "DCCashPaid", "DCCashPaid": "DCCashPaid",
	"exp": "exp", "companyValue": "companyValue",
}

func (s *Service) updateMoney(user int64, payload *jsn.Object) []reply {
	universe := s.get(user, store.Universe)
	profile := save.Profile(universe)
	if profile == nil {
		return nil
	}
	previousCash, previousPaid := profile.Num("DCCash", 0), profile.Num("DCCashPaid", 0)
	security := jsn.AsObject(payload.Get("security"))
	hadSnapshot := hasSecuritySnapshot(security)
	switch payload.Str("action") {
	case "first_visit":
		profile.Set("firstVisit", payload.StrOr("value", "1"))
	case "firstPartner":
		profile.Set("firstPartner", payload.StrOr("value", "1"))
	}
	s.moneyAction(user, payload, universe, hadSnapshot)

	for _, key := range payload.Keys() {
		if target := moneyKeys[key]; target != "" && present(payload, key) {
			profile.Set(target, payload.Str(key))
		}
	}
	applySecurity(profile, security)
	s.reconcilePurchase(profile, payload, previousCash, previousPaid, hadSnapshot)
	s.put(user, store.Universe, universe)
	return nil
}

// moneyAction runs the action of update_money. Without a security snapshot the server books the money itself.
func (s *Service) moneyAction(user int64, payload, universe *jsn.Object, hadSnapshot bool) {
	profile := save.Profile(universe)
	level := s.rules.Level(jsn.OrZero(profile.Num("exp", 0)))
	value := payload.StrOr("value", "")
	switch payload.Str("action") {
	case "exchange": // cash -> coins
		golds := payload.Num("value", 0)
		if !hadSnapshot && jsn.Finite(golds) && golds > 0 && profile.Num("DCCash", 0) >= golds {
			addToProfile(profile, "DCCash", -golds)
			addToProfile(profile, "DCCoins", golds*s.rules.CashToCoins)
		}
	case "unlockItem":
		if value != "" {
			doc := s.get(user, store.Unlocked)
			if addUnlockedItem(doc, value) {
				s.put(user, store.Unlocked, doc)
			}
		}
	case "service":
		contract := payload.Num("id", 0)
		if s.purchaseService(profile, value, contract, s.now()) && !hadSnapshot {
			if def, ok := s.serviceDefinition(value, contract); ok {
				coins, cash := def.priceCoins, def.priceCash
				if payload.Num("offer", 0) == 1 {
					coins, cash = def.offerCoins, def.offerCash
				}
				addToProfile(profile, "DCCoins", -coins)
				addToProfile(profile, "DCCash", -cash)
			}
		}
	case "reward":
		if !hadSnapshot {
			exp, coins, cash := s.newsFeedReward(value)
			addToProfile(profile, "exp", exp)
			addToProfile(profile, "DCCoins", coins)
			addToProfile(profile, "DCCash", cash)
		}
	case "openBox", "briefcase":
		s.openBox(user, payload, profile, level, hadSnapshot)
	case "rentAccelerator":
		sku, percent, ok := s.acceleratorStorage(payload.StrOr("sku", ""))
		if ok {
			storage := s.get(user, store.Storage)
			if adjustStorage(storage, sku, -1) {
				s.put(user, store.Storage, storage)
			}
		}
		s.accelerateRent(universe, payload.StrOr("itemSid", ""), percent)
	case "dailyBonusDone":
		hours := s.rules.Setting("dailyBonusMinTime", 24)
		s.setMeta(userKey("daily_bonus_at_", user), num(float64(s.now())+hours*3_600_000))
		if !hadSnapshot {
			addToProfile(profile, "DCCoins", dailyBonusCoins(s.rules)*4)
		}
	}
}

func dailyBonusCoins(r *rules.Rules) float64 {
	if _, ok := r.Settings["dailyBonus"]; !ok {
		return 5000
	}
	return jsn.OrZero(r.Settings.Num("dailyBonus"))
}

func (s *Service) openBox(user int64, payload, profile *jsn.Object, level float64, hadSnapshot bool) {
	prize, known := s.boxPrizes[payload.StrOr("prize", "")]
	kind := payload.StrOr("type", prize["giftType"])
	value := payload.StrOr("value", prize["value"])
	amount := jsn.OrZero(jsn.ParseNumber(value))
	storage := s.get(user, store.Storage)
	changed := false
	if known {
		box, ok := prize["item"]
		if !ok {
			box = "undefined"
		}
		changed = adjustStorage(storage, box, -1)
	}
	switch {
	case kind == "move":
		changed = adjustStorage(storage, "move", amount) || changed
	case kind == "item" && value != "":
		changed = adjustStorage(storage, value, 1) || changed
	case hadSnapshot:
	case kind == "cash":
		addToProfile(profile, "DCCoins", amount*level)
	case kind == "gold":
		addToProfile(profile, "DCCash", amount)
	}
	if changed {
		s.put(user, store.Storage, storage)
	}
}

// accelerateRent shortens the running rent contract (state 1, mode 4) of an item once.
func (s *Service) accelerateRent(universe *jsn.Object, sid string, percent float64) {
	company, i := save.FindItem(universe, sid)
	if sid == "" || company == nil {
		return
	}
	state := save.State(jsn.AsObject(company.Array("Company").Items[i]))
	if state.Str("id") != "1" || state.Str("mode") != "4" || state.Str("accelerated") == "1" {
		return
	}
	state.Set("accelerated", "1")
	left := state.Num("time", 0)
	total := s.rules.ContractMs(state.Str("contractSku"))
	if jsn.Finite(left) && total > 0 && percent > 0 {
		state.Set("time", num(math.Max(left-math.Trunc(total*percent/100), 0)))
		state.Set("savedAt", num(float64(s.now())))
	}
}
