package game

import (
	"math"
	"slices"
	"strconv"
	"time"

	"mcity/jsn"
	"mcity/save"
	"mcity/store"
)

// NPCFriendIDs are the Facebook-style ids of the offline friends (Ronald, Cindy, Sheik). They are not the NPC ids of the
// original: its client drops those from the friend list and can only invest in a listed friend.
var NPCFriendIDs = [3]string{"100000000000101", "100000000000102", "100000000000103"}

const (
	visitorUpgradesPerDay = 5
	upgradesKey           = "__npcUpgradeRecords"
	ledgerKey             = "__npcFriendUpgradeLedger"
)

var ownerDefault = strconv.FormatInt(store.DefaultUserID, 10)

type upgrade struct{ owner, sid, visitor, kind, day string }

func upgradeRecords(doc *jsn.Object) []upgrade {
	var out []upgrade
	for _, v := range doc.Array(upgradesKey).List() {
		e := jsn.AsObject(v)
		u := upgrade{e.StrOr("ownerId", ownerDefault), e.Str("sid"), e.Str("visitorExtId"), e.StrOr("type", "0"), e.Str("dayKey")}
		if u.sid != "" && u.visitor != "" && u.day != "" {
			out = append(out, u)
		}
	}
	return out
}

func setUpgradeRecords(doc *jsn.Object, records []upgrade) {
	list := jsn.Arr()
	for _, u := range records {
		list.Push(jsn.Obj("ownerId", u.owner, "sid", u.sid, "visitorExtId", u.visitor, "type", u.kind, "dayKey", u.day))
	}
	doc.Set(upgradesKey, list)
}

// localDayKey is the YYYY-MM-DD of t (in its zone) plus offset days.
func localDayKey(t time.Time, offset int) string {
	y, m, d := t.Date()
	return time.Date(y, m, d+offset, 12, 0, 0, 0, time.UTC).Format("2006-01-02")
}

func (s *Service) dayKey(offset int) string {
	return localDayKey(time.UnixMilli(s.now()).In(time.Local), offset)
}

// targetOwner is the city a payload is about.
func targetOwner(payload *jsn.Object, key string) float64 {
	id := payload.Num(key, payload.Num("targetUserId", payload.Num("ownerId", float64(store.DefaultUserID))))
	if !jsn.Finite(id) {
		return float64(store.DefaultUserID)
	}
	return id
}

// upgradeOwner is targetOwner, looking an unnamed owner of the item up in the NPC cities.
func upgradeOwner(payload *jsn.Object, sid string) float64 {
	id := targetOwner(payload, "ownerId")
	if id != float64(store.DefaultUserID) || sid == "" {
		return id
	}
	for _, npc := range []float64{100, 101} {
		if company, _ := save.FindItem(save.NeighborCity(npc, 0), sid); company != nil {
			return npc
		}
	}
	return id
}

// upgradeEligible: an item on rent (state 1) that is not the headquarter.
func upgradeEligible(universe *jsn.Object, sid string) bool {
	company, i := save.FindItem(universe, sid)
	if company == nil {
		return false
	}
	item := jsn.AsObject(company.Array("Company").Items[i])
	return item.Str("sku") != "HeadQuarter" && save.State(item).Str("id") == "1"
}

// city is the universe of an upgrade owner: the player's own, an NPC's, or nil.
func city(player *jsn.Object, owner float64) *jsn.Object {
	if owner == float64(store.DefaultUserID) {
		return player
	}
	if owner != math.Trunc(owner) {
		return nil
	}
	return save.NeighborCity(owner, math.Trunc(save.Profile(player).Num("bossGenre", 0)))
}

func (s *Service) upgradesList(user int64, _ string, dat any) []reply {
	owner := targetOwner(jsn.AsObject(dat), "userId")
	player := s.get(user, store.Universe)
	visitor := save.Profile(player).Str("extId")
	universe := city(player, owner)
	today := s.dayKey(0)
	var children []any
	available := s.upgradesPerDay
	for _, u := range upgradeRecords(s.get(user, store.Upgrades)) {
		if u.owner != num(owner) || u.day != today || !upgradeEligible(universe, u.sid) {
			continue
		}
		if u.visitor == visitor {
			available--
		}
		children = append(children, save.Element("upgrade", nil, "sid", u.sid, "extId", u.visitor))
	}
	return one(save.ForClient(save.Element("upgradesList", children, "upgradesUniverseAvailable", strconv.Itoa(max(available, 0)))))
}

// addUpgrade records the player's upgrade of a house: once per house and day, up to the daily limit per city.
func (s *Service) addUpgrade(user int64, payload *jsn.Object) []reply {
	sid := payload.StrOr("sid", "")
	if sid == "" {
		return nil
	}
	owner := upgradeOwner(payload, sid)
	player := s.get(user, store.Universe)
	visitor := save.Profile(player).Str("extId")
	if !upgradeEligible(city(player, owner), sid) {
		return nil
	}
	doc := s.get(user, store.Upgrades)
	oldest, today, ownerKey := s.dayKey(-7), s.dayKey(0), num(owner)
	records := slices.DeleteFunc(upgradeRecords(doc), func(u upgrade) bool { return u.day < oldest })
	count := 0
	for _, u := range records {
		if u.owner == ownerKey && u.visitor == visitor && u.day == today {
			if u.sid == sid {
				return nil
			}
			count++
		}
	}
	if count >= s.upgradesPerDay {
		return nil
	}
	setUpgradeRecords(doc, append(records, upgrade{ownerKey, sid, visitor, payload.StrOr("type", "0"), today}))
	s.put(user, store.Upgrades, doc)
	if security := jsn.AsObject(payload.Get("security")); hasSecuritySnapshot(security) {
		if profile := save.Profile(player); profile != nil {
			applySecurityGains(profile, security)
			s.put(user, store.Universe, player)
		}
	}
	return nil
}

// removeAppliedUpgrades drops the upgrades of an own item once its rent is collected with them.
func (s *Service) removeAppliedUpgrades(user int64, sid string) {
	doc := s.get(user, store.Upgrades)
	records := upgradeRecords(doc)
	n := len(records)
	records = slices.DeleteFunc(records, func(u upgrade) bool { return u.owner == ownerDefault && u.sid == sid })
	if len(records) != n {
		setUpgradeRecords(doc, records)
		s.put(user, store.Upgrades, doc)
	}
}

// grantNPCUpgrades lets the NPC friends upgrade up to limit of the player's houses each per day, in city order, Ronald
// first. The ledger keeps a house collected today from being upgraded again. It reports whether doc changed.
func grantNPCUpgrades(player, doc *jsn.Object, today string, limit int) bool {
	if save.Profile(player).Str("tutorialEnd") != "1" {
		return false
	}
	var houses []string
	for _, v := range save.Company(player, "whose", "0").Array("Company").List() {
		item := jsn.AsObject(v)
		if sid := item.Str("sid"); sid != "" && save.Is(v, "Item") && save.IsHouse(item.Str("sku")) && upgradeEligible(player, sid) {
			houses = append(houses, sid)
		}
	}
	type grant struct{ sid, visitor, day string }
	var given []grant
	for _, v := range doc.Array(ledgerKey).List() {
		e := jsn.AsObject(v)
		given = append(given, grant{e.Str("sid"), e.Str("visitorExtId"), e.Str("dayKey")})
	}
	records := upgradeRecords(doc)
	changed := false
	for _, npc := range NPCFriendIDs {
		count := 0
		for _, g := range given {
			if g.visitor == npc && g.day == today {
				count++
			}
		}
		for _, sid := range houses {
			if count >= limit {
				break
			}
			if slices.ContainsFunc(records, func(u upgrade) bool { return u.owner == ownerDefault && u.sid == sid && u.day == today }) ||
				slices.ContainsFunc(given, func(g grant) bool { return g.sid == sid && g.day == today }) {
				continue
			}
			records = append(records, upgrade{ownerDefault, sid, npc, "0", today})
			given = append(given, grant{sid, npc, today})
			count++
			changed = true
		}
	}
	if changed {
		setUpgradeRecords(doc, records)
		ledger := jsn.Arr()
		for _, g := range given {
			if g.day >= today {
				ledger.Push(jsn.Obj("sid", g.sid, "visitorExtId", g.visitor, "dayKey", g.day))
			}
		}
		doc.Set(ledgerKey, ledger)
	}
	return changed
}
