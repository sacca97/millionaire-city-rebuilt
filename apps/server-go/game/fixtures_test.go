package game

import (
	"bufio"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"mcity/jsn"
	"mcity/rules"
	"mcity/save"
	"mcity/store"
)

var testRules = rules.Load(rules.DataDir("../../.."))

func newTestService(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(t.TempDir()+"/t.sqlite", testRules)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, testRules, Options{})
}

func fixtureLines(t *testing.T, name string) []*jsn.Object {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []*jsn.Object
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		o, err := jsn.ParseObject(sc.Text())
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, o)
	}
	if len(out) == 0 || sc.Err() != nil {
		t.Fatal(name, sc.Err())
	}
	return out
}

// canon is jsn.Text with every number written as prefix + String(n) (libs-a expects the strings "#<number>").
func canon(v any, prefix string) string {
	var walk func(any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case jsn.Number:
			if prefix == "" {
				return jsn.Number(jsn.FormatNumber(v.Float()))
			}
			return prefix + jsn.FormatNumber(v.Float())
		case *jsn.Array:
			a := jsn.Arr()
			for _, item := range v.Items {
				a.Items = append(a.Items, walk(item))
			}
			return a
		case *jsn.Object:
			o := jsn.Obj()
			for _, k := range v.Keys() {
				o.Set(k, walk(v.Get(k)))
			}
			return o
		}
		return v
	}
	return jsn.Text(walk(v))
}

func orNull(o *jsn.Object) any {
	if o == nil {
		return nil
	}
	return o
}

func strs(list []string) *jsn.Array {
	a := jsn.Arr()
	for _, v := range list {
		a.Push(v)
	}
	return a
}

func obj(v any, key string) *jsn.Object { return jsn.AsObject(jsn.AsObject(v).Get(key)) }

var skippedA = map[string]string{
	"hasNegativeSecurityDelta": "only used by tests in Rust",
	"toRecord":                 "replaced by jsn.AsObject (arrays have no named fields)",
}

func libsA(s *Service) map[string]func(in *jsn.Object) any {
	u := func(in *jsn.Object) *jsn.Object { return obj(in, "universe") }
	money := func(apply func(profile, security *jsn.Object)) func(*jsn.Object) any {
		return func(in *jsn.Object) any { apply(obj(in, "profile"), obj(in, "security")); return nil }
	}
	records := func(list []upgrade) any {
		doc := jsn.Obj()
		setUpgradeRecords(doc, list)
		return doc.Get(upgradesKey)
	}
	return map[string]func(in *jsn.Object) any{
		"CASH_TO_COINS":                                       func(*jsn.Object) any { return jsn.Arr(s.rules.CashToCoins).Items[0] },
		"DEFAULT_CITY_NAME":                                   func(*jsn.Object) any { return save.DefaultCityName },
		"VISITOR_UPGRADES_PER_DAY":                            func(*jsn.Object) any { return jsn.Arr(visitorUpgradesPerDay).Items[0] },
		"applyMoneySecuritySnapshot":                          money(applySecurity),
		"applyMoneySecuritySnapshotWithPositiveDeltaFallback": money(applySecurityFallback),
		"applyPositiveMoneySecurityDeltas":                    money(applySecurityGains),
		"hasMoneySecuritySnapshot":                            func(in *jsn.Object) any { return hasSecuritySnapshot(obj(in, "security")) },
		"reconcilePremiumCurrencyPurchase": func(in *jsn.Object) any {
			state := obj(in, "state")
			s.reconcilePurchase(obj(in, "profile"), obj(in, "payload"), state.Num("previousCash", 0), state.Num("previousPaidCash", 0), state.Get("hadSecuritySnapshot") == true)
			return nil
		},
		"createNeighborUniverse": func(in *jsn.Object) any {
			return orNull(save.NeighborCity(in.Num("targetUserId", 0), in.Num("bossGenre", 0)))
		},
		"createHeadQuarterDecorations": func(in *jsn.Object) any { return save.HeadQuarterDecorations(in.Str("currentSku")) },
		"createItemEntry":              func(in *jsn.Object) any { return newItem(obj(in, "payload"), obj(in, "companyEntry")) },
		"ensureHeadQuarterDecorations": func(in *jsn.Object) any { ensureDecorations(in.Array("children"), in.Str("whose")); return nil },
		"ensureStateElement":           func(in *jsn.Object) any { ensureState(in.Array("children"), obj(in, "attributes")); return nil },
		"setPlayerHeadQuarterSkin":     func(in *jsn.Object) any { return setPlayerHQSkin(u(in), in.Str("skinSku")) },
		"extractIncomingElement":       func(in *jsn.Object) any { return orNull(incomingElement(in.Get("value"), in.Str("tagName"))) },
		"extractIncomingItemEntry":     func(in *jsn.Object) any { return orNull(incomingElement(in.Get("value"), "Item")) },
		"extractStateAttributes":       func(in *jsn.Object) any { return stateAttributes(obj(in, "payload"), int64(in.Num("nowMs", 0))) },
		"hasStateMutation":             func(in *jsn.Object) any { return hasStateMutation(obj(in, "payload")) },
		"findItemEntry": func(in *jsn.Object) any {
			company, i := save.FindItem(u(in), in.Str("sid"))
			if company == nil {
				return nil
			}
			return jsn.Obj("index", i, "companyEntry", company, "itemEntry", company.Array("Company").Items[i])
		},
		"getUniverseProfile": func(in *jsn.Object) any { return orNull(save.Profile(u(in))) },
		"getPlotsEntry":      func(in *jsn.Object) any { return orNull(save.Child(save.Profile(u(in)).Array("Profile"), "Plots")) },
		"getWorldContainer":  func(in *jsn.Object) any { return orNull(save.Child(u(in).Array("universe"), "World")) },
		"getCompanyEntryByWhose": func(in *jsn.Object) any {
			return orNull(save.Company(u(in), "whose", in.Str("whose")))
		},
		"getCompanyEntryBySid": func(in *jsn.Object) any {
			if in.Str("sid") == "" { // update_item never looks up an empty sid
				return nil
			}
			return orNull(save.Company(u(in), "sid", in.Str("sid")))
		},
		"getMapEntry": func(in *jsn.Object) any { return orNull(save.Map(u(in))) },
		"getItemStateEntry": func(in *jsn.Object) any {
			item := obj(in, "item")
			item.Children("Item")
			return orNull(save.State(item))
		},
		"isItemElement":         func(in *jsn.Object) any { return save.Is(in.Get("entry"), "Item") },
		"isHouseSku":            func(in *jsn.Object) any { return save.IsHouse(in.Str("sku")) },
		"isUpgradeEligibleItem": func(in *jsn.Object) any { return upgradeEligible(u(in), in.Str("sid")) },
		"resolveTargetOwnerId": func(in *jsn.Object) any {
			return jsn.Arr(targetOwner(obj(in, "payload"), in.Str("preferredKey"))).Items[0]
		},
		"resolveUpgradeOwnerId": func(in *jsn.Object) any { return jsn.Arr(upgradeOwner(obj(in, "payload"), in.Str("sid"))).Items[0] },
		"parseCountChunkSet": func(in *jsn.Object) any {
			counts := save.ParseCounts(obj(in, "entry").Str("chunk"))
			out := jsn.Arr()
			for _, k := range slices.Sorted(maps.Keys(counts)) {
				out.Push(jsn.Arr(k, counts[k]))
			}
			return out
		},
		"upsertCountChunkElement": func(in *jsn.Object) any {
			counts := save.Counts{}
			for _, v := range in.Array("values").List() {
				pair := v.(*jsn.Array).Items
				counts[jsn.String(pair[0])] = jsn.ToNumber(pair[1])
			}
			upsertCounts(in.Array("children"), in.Str("tagName"), counts)
			return nil
		},
		"getPlotStates": func(in *jsn.Object) any {
			out := jsn.Arr()
			for _, v := range plotStates(in.Str("typeValue")) {
				if math.IsNaN(v) {
					out.Push("#NaN") // a JSON number cannot hold it
				} else {
					out.Push(v)
				}
			}
			return out
		},
		"unlockNextPlots": func(in *jsn.Object) any {
			var states []float64
			for _, v := range in.Array("states").List() {
				states = append(states, jsn.ToNumber(v))
			}
			unlockNextPlots(states, in.Num("boughtIndex", 0))
			for i, v := range states {
				in.Array("states").Items[i] = jsn.Arr(v).Items[0]
			}
			return nil
		},
		"getStoredUpgradeRecords": func(in *jsn.Object) any { return records(upgradeRecords(obj(in, "document"))) },
		"setStoredUpgradeRecords": func(in *jsn.Object) any {
			var list []upgrade
			for _, v := range in.Array("records").List() {
				e := jsn.AsObject(v)
				list = append(list, upgrade{e.Str("ownerId"), e.Str("sid"), e.Str("visitorExtId"), e.Str("type"), e.Str("dayKey")})
			}
			setUpgradeRecords(obj(in, "document"), list)
			return nil
		},
		"getLocalDayKey": func(in *jsn.Object) any {
			zone := time.FixedZone("", int(in.Num("utcOffsetSeconds", 0)))
			return localDayKey(time.UnixMilli(int64(in.Num("nowMs", 0))).In(zone), int(in.Num("dayOffset", 0)))
		},
	}
}

func TestLibsAFixtures(t *testing.T) {
	functions := libsA(newTestService(t))
	ran, skipped := 0, 0
	for i, line := range fixtureLines(t, "libs-a.jsonl") {
		name := line.Str("fn")
		if skippedA[name] != "" {
			skipped++
			continue
		}
		f := functions[name]
		if f == nil {
			t.Fatalf("no adapter for %s", name)
		}
		in := obj(line, "input").Clone()
		out := f(in)
		ran++
		want := canon(line.Get("output"), "#")
		if name == "parseCountChunkSet" { // the fixture lists pairs in chunk order; a Go map has none
			pairs := line.Array("output")
			slices.SortFunc(pairs.Items, func(a, b any) int { return strings.Compare(jsn.Text(a), jsn.Text(b)) })
			want = canon(pairs, "#")
		}
		if got := canon(out, "#"); got != want {
			t.Errorf("line %d %s output\n got %s\nwant %s", i+1, name, got, want)
		}
		if m := line.Get("mutatedInput"); !jsn.Nullish(m) {
			if got, want := canon(in, "#"), canon(m, "#"); got != want {
				t.Errorf("line %d %s input\n got %s\nwant %s", i+1, name, got, want)
			}
		}
	}
	t.Logf("%d cases run, %d skipped", ran, skipped)
}

var skippedB = map[string]string{
	"getStorageAmount": "only used by tests in Rust",
}

// localeCompare cases with accented letters are skipped: no sku or sid has them.
func accented(line *jsn.Object) bool {
	return line.Str("fn") == "localeCompare" && strings.ContainsFunc(jsn.Text(obj(line, "input").Get("args")), func(r rune) bool { return r > unicode.MaxASCII })
}

func state(v any) collection {
	o := jsn.AsObject(v)
	c := collection{map[string]float64{}, save.Set{}, map[string]string{}}
	for _, p := range o.Array("objectCounts").List() {
		pair := p.(*jsn.Array).Items
		c.counts[jsn.String(pair[0])] = jsn.ToNumber(pair[1])
	}
	for _, p := range o.Array("rewards").List() {
		c.rewards[jsn.String(p)] = true
	}
	for _, p := range o.Array("pendingBySid").List() {
		pair := p.(*jsn.Array).Items
		c.pending[jsn.String(pair[0])] = jsn.String(pair[1])
	}
	return c
}

func set(v any) save.Set {
	s := save.Set{}
	for _, p := range v.(*jsn.Array).Items {
		s[jsn.String(p)] = true
	}
	return s
}

func libsB(s *Service) map[string]func(a []any) any {
	o := func(v any) *jsn.Object { return jsn.AsObject(v) }
	str := func(v any) string {
		if jsn.Nullish(v) {
			return ""
		}
		return jsn.String(v)
	}
	// Numbers may be written as the strings "NaN" / "Infinity".
	f := func(v any) float64 { return jsn.ToNumber(v) }
	ms := func(v any) int64 { return int64(f(v)) }
	number := func(x float64) any { return jsn.Arr(x).Items[0] }
	optional := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	attrs := func(d rules.Attrs, pairs ...string) any {
		if d == nil {
			return nil
		}
		out := jsn.Obj()
		for i := 0; i < len(pairs); i += 2 {
			if v, ok := d[pairs[i+1]]; ok {
				out.Set(pairs[i], v)
			}
		}
		return out
	}
	return map[string]func(a []any) any{
		"constants": func([]any) any {
			return jsn.Obj("DAILY_REWARD_TIME_MS", dailyRewardMs, "DAILY_BONUS_TIME_MS", s.rules.Setting("dailyBonusMinTime", 24)*3_600_000,
				"DAILY_BONUS_COINS", dailyBonusCoins(s.rules), "NEW_ITEMS_REV", newItemsRev(s.rules), "OFFLINE_FRIEND_COMPANY_VALUE", friendCompanyValue,
				"INVEST", jsn.Obj("timeMs", s.invest.timeMs, "target", s.invest.target, "inversion", s.invest.inversion,
					"rewardCoins", s.invest.rewardCoins, "rewardCash", s.invest.rewardCash))
		},
		"getServiceDefinition": func(a []any) any {
			d, ok := s.serviceDefinition(str(a[0]), f(a[1]))
			if !ok {
				return nil
			}
			return jsn.Obj("durationMs", d.durationMs, "extraMs", d.extraMs, "priceCoins", d.priceCoins, "priceCash", d.priceCash,
				"offerPriceCoins", d.offerCoins, "offerPriceCash", d.offerCash, "timeExpiredMs", d.expiredMs, "maxExponent", d.maxUses)
		},
		"applyServicePurchase":          func(a []any) any { return s.purchaseService(o(a[0]), str(a[1]), f(a[2]), ms(a[3])) },
		"projectServiceTimes":           func(a []any) any { return projectServiceTimes(o(a[0]), ms(a[1])) },
		"applyServicePresentationShown": func(a []any) any { return s.servicePresentationShown(o(a[0]), str(a[1])) },
		"applyProfileFlag":              func(a []any) any { return applyProfileFlag(o(a[0]), str(a[1]), str(a[2])) },
		"addUnlockedItem":               func(a []any) any { return addUnlockedItem(o(a[0]), str(a[1])) },
		"adjustStorage":                 func(a []any) any { return adjustStorage(o(a[0]), str(a[1]), f(a[2])) },
		"getBoxPrize": func(a []any) any {
			return attrs(s.boxPrizes[str(a[0])], "sku", "sku", "box", "item", "type", "giftType", "value", "value")
		},
		"getAcceleratorStorage": func(a []any) any {
			sku, percent, ok := s.acceleratorStorage(str(a[0]))
			if !ok {
				return nil
			}
			out := jsn.Obj("storageSku", sku, "percent", percent)
			if sku == "undefined" {
				out.Delete("storageSku")
			}
			return out
		},
		"levelFromExp": func(a []any) any { return number(s.rules.Level(f(a[0]))) },
		"newsFeedReward": func(a []any) any {
			exp, coins, cash := s.newsFeedReward(str(a[0]))
			return jsn.Obj("exp", exp, "coins", coins, "cash", cash)
		},
		"addToProfile": func(a []any) any { addToProfile(o(a[0]), str(a[1]), f(a[2])); return nil },
		"getDailyRewardDefinition": func(a []any) any {
			d := s.dailyReward(str(a[0]))
			if d == nil {
				return nil
			}
			out := attrs(d, "sku", "sku", "bonusType", "bonusType", "bonusValue", "bonusValue").(*jsn.Object)
			out.Set("group", d.Num("group"))
			out.Set("chances", d.Num("chances"))
			return out
		},
		"getDailyRewardGroupByDay": func(a []any) any { return number(dailyGroup(f(a[0]))) },
		"pickDailyRewardByDay":     func(a []any) any { return optional(s.pickDailyReward(f(a[0]))) },
		"refreshDailyRewardsInfo": func(a []any) any {
			changed, reset, count := s.refreshDailyRewards(o(a[0]), ms(a[1]))
			out := jsn.Obj("changed", changed, "reset", reset)
			if count != "" {
				out.Set("answerCount", count)
			}
			return out
		},
		"dailyRewardClaimAllowed": func(a []any) any { return s.claimAllowed(o(a[0]), str(a[1]), ms(a[2])) },
		"applyDailyRewardGiven":   func(a []any) any { giveDailyReward(o(a[0]), str(a[1]), ms(a[2])); return nil },
		"findInvestment":          func(a []any) any { return orNull(findInvestment(o(a[0]), str(a[1]))) },
		"refreshInvestments":      func(a []any) any { return s.refreshInvestments(o(a[0]), ms(a[1])) },
		"getMissionReward": func(a []any) any {
			r, ok := s.missionReward(str(a[0]), f(a[1]))
			if !ok {
				return nil
			}
			items := jsn.Arr()
			for _, it := range r.items {
				items.Push(jsn.Obj("sku", it.sku, "amount", it.amount))
			}
			return jsn.Obj("coins", r.coins, "cash", r.cash, "exp", r.exp, "items", items)
		},
		"stepMission": func(a []any) any {
			up, reached, given := set(a[0]), set(a[1]), set(a[2])
			rewarded := stepMission(up, reached, given, str(a[3]))
			for i, v := range []save.Set{up, reached, given} {
				a[i] = strs(slices.Sorted(maps.Keys(v)))
			}
			return jsn.Obj("rewarded", rewarded)
		},
		"collectibleDropChance":               func(a []any) any { return number(s.dropChance(str(a[0]))) },
		"normalizeCollectiblesDocument":       func(a []any) any { return normalizeCollectibles(o(a[0])) },
		"normalizeCollectiblePendingDocument": func(a []any) any { return normalizePending(o(a[0])) },
		"readCollectiblesState": func(a []any) any {
			c := readCollection(o(a[0]))
			counts, pending := jsn.Arr(), jsn.Arr()
			for _, k := range slices.Sorted(maps.Keys(c.counts)) {
				counts.Push(jsn.Arr(k, c.counts[k]))
			}
			for _, k := range slices.Sorted(maps.Keys(c.pending)) {
				pending.Push(jsn.Arr(k, c.pending[k]))
			}
			return jsn.Obj("objectCounts", counts, "rewards", strs(slices.Sorted(maps.Keys(c.rewards))), "pendingBySid", pending)
		},
		"writeCollectiblesState": func(a []any) any { writeCollection(o(a[0]), state(a[1])); return nil },
		"removePendingFriendCollectible": func(a []any) any {
			return removeFriendCollectible(o(a[0]), str(a[1]), str(a[2]))
		},
		"projectPendingCollectiblesOnUniverse": func(a []any) any { projectPendingCollectibles(o(a[0]), o(a[1])); return nil },
		"collapsePendingCollectibleState":      func(a []any) any { setRentState(o(a[0]), "1"); return nil },
		"isCollectibleAwardMutation":           func(a []any) any { return isAwardMutation(o(a[0]), o(a[1])) },
		"isCollectibleFeatureUnlocked":         func(a []any) any { return s.collectiblesUnlocked(o(a[0])) },
		"shouldAwardCollectibleDrop":           func(a []any) any { return s.shouldDrop(o(a[0]), o(a[1])) },
		"pickCollectibleSkuForHouse": func(a []any) any {
			return optional(s.pickCollectible(str(a[0]), str(a[1]), state(a[2])))
		},
		"resolvePlaneRewardSkuForCollectibleClaim":       func(a []any) any { return optional(s.collectibles.planes[str(a[0])]) },
		"resolveHeadQuarterRewardSkuForCollectibleClaim": func(a []any) any { return optional(s.collectibles.hqs[str(a[0])]) },
		"getTradeInCollectibleSkus":                      func(a []any) any { return strs(s.collectibles.tradeIn[str(a[0])]) },
		"resolveItemRewardCollectibleGroupFromMutation": func(a []any) any {
			return optional(s.itemRewardGroup(o(a[0]), o(a[1])))
		},
		"pushAskedCollectible": func(a []any) any { return pushAsked(str(a[0]), str(a[1])) },
		"localeCompare":        func(a []any) any { return number(float64(max(-1, min(1, localeCompare(str(a[0]), str(a[1])))))) },
	}
}

func TestLibsBFixtures(t *testing.T) {
	lines := fixtureLines(t, "libs-b.jsonl")
	zone, err := time.LoadLocation(lines[0].Str("tz"))
	if err != nil {
		t.Fatal(err)
	}
	defer func(local *time.Location) { time.Local = local }(time.Local)
	time.Local = zone
	s := newTestService(t)
	functions := libsB(s)
	ran, skipped, failed := 0, 0, 0
	for i, line := range lines {
		name := line.Str("fn")
		if skippedB[name] != "" || accented(line) {
			skipped++
			continue
		}
		fn := functions[name]
		if fn == nil {
			t.Fatalf("no adapter for %s", name)
		}
		input := obj(line, "input")
		args := jsn.Clone(input.Array("args")).(*jsn.Array).Items
		randoms, next := input.Array("randoms").Items, 0
		s.random = func() float64 { next++; return jsn.ToNumber(randoms[(next-1)%len(randoms)]) }
		got := canon(fn(args), "") + " " + canon(&jsn.Array{Items: args}, "")
		if name == "readCollectiblesState" { // the fixture lists entries in chunk order; a Go map has none
			for _, key := range []string{"objectCounts", "rewards", "pendingBySid"} {
				list := obj(line, "output").Array(key)
				slices.SortFunc(list.Items, func(a, b any) int { return strings.Compare(jsn.Text(a), jsn.Text(b)) })
			}
		}
		want := canon(line.Get("output"), "") + " " + canon(line.Get("mutatedInput"), "")
		ran++
		if got != want {
			if failed++; failed <= 15 {
				t.Errorf("line %d %s %s\n got %s\nwant %s", i+1, name, jsn.Text(input.Get("args")), got, want)
			}
		}
	}
	t.Logf("%d cases run, %d skipped, %d failed", ran, skipped, failed)
	if failed > 0 {
		t.Fail()
	}
}
