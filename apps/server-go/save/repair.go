package save

import (
	"slices"

	"mcity/jsn"
	"mcity/rules"
)

const (
	tutorialHouse = "houses_001_001"
	tutorialTree  = "decorations_tree_01"
)

// Land and roads the tutorial unlocks.
var (
	tutorialTerrain = []string{"5:2", "5:3"}
	tutorialRoads   = []string{"3:4", "4:4"}
)

// NormalizeCompletedTutorial brings the timers of a city up to date and repairs what older servers got wrong in cities whose
// tutorial has ended. It reports whether anything changed.
func NormalizeCompletedTutorial(r *rules.Rules, universe *jsn.Object, now int64) bool {
	profile, mine, land := Profile(universe), Company(universe, "whose", "0"), Map(universe)
	if profile == nil || mine == nil || land == nil || profile.Str("tutorialEnd") != "1" {
		return false
	}
	items, sid := mine.Children("Company"), mine.StrOr("sid", "1")

	changed := false
	did := func(c bool) { changed = c || changed }
	if boss := jsn.Trim(profile.Str("bossGenre")); boss != "0" && boss != "1" {
		did(profile.Update("bossGenre", "0"))
	}
	did(repairMissions(r, profile))
	if rival := Company(universe, "whose", "1"); rival != nil {
		did(moveBoughtItems(rival.Children("Company"), items, sid))
	}
	did(mergeDuplicateHouse(r, items, now))
	did(updateTimers(r, items, now))
	// 50 gold alone is worth 3,000,000, so a lower company value means the gold is the old starter gift, not earned.
	if profile.Str("DCCash") == "50" && profile.Num("companyValue", 0) < 1_000_000 {
		did(profile.Update("DCCash", "0"))
	}
	if findItem(items, func(item *jsn.Object) bool { return item.Str("sku") == "HeadQuarter" }) >= 0 {
		return changed
	}

	// Without an HQ the save lost what the tutorial builds.
	items.Push(headQuarter(nextSid(items), sid, "-1", "-3", "HeadQuarter_01"))
	NormalizeRent(r, placeTutorialItem(items, sid, tutorialHouse, "4", "2").Children("Item"), now)
	tree := placeTutorialItem(items, sid, tutorialTree, "4", "1").Children("Item")
	if state := Child(tree, "State"); state != nil {
		state.Set("id", "5")
	} else {
		tree.PushFront(Element("State", nil, "id", "5"))
	}
	addTiles(land, "Terrain", tutorialTerrain)
	addTiles(land, "Road", tutorialRoads)
	return true
}

// NormalizeIncompleteTutorial takes back what the end of the tutorial gives, so that the client can run the tutorial again.
func NormalizeIncompleteTutorial(universe *jsn.Object) bool {
	profile, land := Profile(universe), Map(universe)
	if profile == nil || land == nil || profile.Str("tutorialEnd") == "1" {
		return false
	}
	changed := false
	if items := Company(universe, "whose", "0").Array("Company"); items != nil {
		before := len(items.Items)
		items.Items = slices.DeleteFunc(items.Items, func(v any) bool { return Is(v, "Item") && at(v.(*jsn.Object), tutorialTree, "4", "1") })
		changed = len(items.Items) != before
	}
	children := land.Children("Map")
	for tag, tiles := range map[string][]string{"Terrain": tutorialTerrain, "Road": tutorialRoads} {
		set := ChunkSet(children, tag)
		before := len(set)
		for _, tile := range tiles {
			delete(set, tile)
		}
		if len(set) != before {
			SetChunk(children, tag, set.String())
			changed = true
		}
	}
	return changed
}

func addTiles(land *jsn.Object, tag string, tiles []string) {
	set := ChunkSet(land.Children("Map"), tag)
	for _, tile := range tiles {
		set[tile] = true
	}
	SetChunk(land.Children("Map"), tag, set.String())
}

func at(item *jsn.Object, sku, x, y string) bool {
	return item.Str("sku") == sku && item.Str("x") == x && item.Str("y") == y
}

func findItem(items *jsn.Array, match func(*jsn.Object) bool) int {
	return slices.IndexFunc(items.List(), func(v any) bool { return Is(v, "Item") && match(v.(*jsn.Object)) })
}

func nextSid(items *jsn.Array) string {
	highest := 0.0
	for _, v := range items.List() {
		highest = max(highest, jsn.OrZero(jsn.AsObject(v).Num("sid", 0)))
	}
	return jsn.FormatNumber(highest + 1)
}

// placeTutorialItem moves the first item of this kind to its tutorial place, or builds it there.
func placeTutorialItem(items *jsn.Array, companySid, sku, x, y string) *jsn.Object {
	i := findItem(items, func(item *jsn.Object) bool { return item.Str("sku") == sku })
	if i < 0 {
		item := newItem(nextSid(items), companySid, sku, x, y)
		items.Push(item)
		return item
	}
	item := items.Items[i].(*jsn.Object)
	item.Set("x", x)
	item.Set("y", y)
	item.Set("csid", companySid)
	item.Set("isSuspended", "0")
	return item
}

func updateTimers(r *rules.Rules, items *jsn.Array, now int64) bool {
	changed := false
	for _, v := range items.List() {
		item := jsn.AsObject(v)
		state := State(item)
		switch {
		case state == nil:
		case state.Str("id") == "0":
			changed = NormalizeConstruction(state, now) || changed
		case IsHouse(item.Str("sku")):
			changed = NormalizeRent(r, item.Array("Item"), now) || changed
		}
	}
	return changed
}

// moveBoughtItems gives the player the rival's buildings that were bought (state 1) but left with the rival.
func moveBoughtItems(rival, mine *jsn.Array, companySid string) bool {
	changed := false
	for i := len(rival.Items) - 1; i >= 0; i-- {
		item := jsn.AsObject(rival.Items[i])
		if State(item).Str("id") != "1" {
			continue
		}
		rival.Remove(i)
		item.Set("csid", companySid)
		mine.Push(item)
		changed = true
	}
	return changed
}

// mergeDuplicateHouse removes the ghost of the tutorial house that an old server left at 0:0. The more advanced rent state wins.
func mergeDuplicateHouse(r *rules.Rules, items *jsn.Array, now int64) bool {
	house := findItem(items, func(item *jsn.Object) bool { return at(item, tutorialHouse, "4", "2") })
	ghost := findItem(items, func(item *jsn.Object) bool { return at(item, tutorialHouse, "0", "0") })
	if house < 0 || ghost < 0 {
		return false
	}
	children := items.Items[house].(*jsn.Object).Array("Item")
	if state := State(items.Items[ghost].(*jsn.Object)); rentProgress(state) > rentProgress(Child(children, "State")) {
		if Child(children, "State") == nil {
			children.PushFront(state)
		} else {
			ReplaceChild(children, "State", state)
		}
	}
	items.Remove(ghost)
	NormalizeRent(r, children, now)
	return true
}

func rentProgress(state *jsn.Object) int {
	mode, contract := state.Str("mode"), jsn.Trim(state.Str("contractSku")) != ""
	switch {
	case contract && mode == "4" && state.Num("time", 0) > 0:
		return 4
	case contract && slices.Contains([]string{"5", "6", "7", "14", "15"}, mode):
		return 3
	case state.Str("id") == "1" && mode == "1":
		return 2
	case state.Str("id") == "1":
		return 1
	}
	return 0
}

// repairMissions marks tutorial missions as given (reward collected) when the counters show they were done, because older
// servers lost some of them and the client would offer them forever.
func repairMissions(r *rules.Rules, profile *jsn.Object) bool {
	children := profile.Children("Profile")
	missions := ChildOrNew(children, "Missions").Children("Missions")
	up, reached, given := ChunkSet(missions, "Up"), ChunkSet(missions, "Reached"), ChunkSet(missions, "Given")

	changed := false
	give := func(sku string) {
		if !given[sku] || up[sku] || reached[sku] {
			changed = true
		}
		given[sku] = true
		delete(up, sku)
		delete(reached, sku)
	}

	poll := ChildOrNew(children, "PollManager").Children("PollManager")
	if Child(poll, "Count") == nil {
		SetChunk(poll, "Count", "")
		changed = true
	}
	counts := ParseCounts(Child(poll, "Count").Str("chunk"))

	if name := jsn.Trim(profile.Str("cityname")); name != "" && name != DefaultCityName {
		give("1")
	}
	for _, done := range [][2]string{
		{"2", "buycommerce_pizza"}, {"5", "instantBuild"}, {"18", "checkInfluencecommerce_pizza"}, {"31", "collectcommerce_pizza"},
	} {
		if counts[done[1]] >= 1 {
			give(done[0])
		}
	}
	switch {
	case len(given) == 0:
		changed = profile.Update("firstMission", "1") || changed
	case given["1"] && profile.StrOr("firstMission", "0") != "0":
		profile.Set("firstMission", "0")
		changed = true
	}

	// The counter of a mission with a condition counts how many conditions of its event were met, in file order.
	level, conditions := r.ProfileLevel(profile), map[string]float64{}
	for _, m := range r.Missions {
		event := m.Trim("type") + m.Trim("parameter")
		need := jsn.OrZero(m.Num("amount"))
		if need <= 0 {
			continue
		}
		if m.Trim("condition") != "" {
			conditions[event]++
			need = conditions[event]
		}
		sku, unlock := m.Trim("sku"), m.Trim("unlockSku")
		if (sku == "10" || sku == "25" || sku == "26") && !given[sku] && counts[event] >= need &&
			(unlock == "" || reached[unlock] || given[unlock]) && level >= jsn.OrZero(m.Num("unlockLevel")) {
			give(sku)
		}
	}

	SetChunk(missions, "Up", up.String())
	SetChunk(missions, "Reached", reached.String())
	SetChunk(missions, "Given", given.String())
	return changed
}
