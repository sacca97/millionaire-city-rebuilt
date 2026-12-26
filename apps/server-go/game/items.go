package game

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"mcity/jsn"
	"mcity/rules"
	"mcity/save"
	"mcity/store"
)

var stateKeys = []string{"mode", "time", "contractSku", "accelerated", "contractGroupSku", "doubleRent"}

func present(o *jsn.Object, key string) bool { return !jsn.Nullish(o.Get(key)) }

func hasStateMutation(payload *jsn.Object) bool {
	return present(payload, "state") || slices.ContainsFunc(stateKeys, func(k string) bool { return present(payload, k) })
}

// stateAttributes are the <State> attributes a payload carries; savedAt is stamped on a running timer.
func stateAttributes(payload *jsn.Object, now int64) *jsn.Object {
	attrs := jsn.Obj()
	if present(payload, "state") {
		attrs.Set("id", payload.Str("state"))
	}
	for _, key := range stateKeys {
		if present(payload, key) {
			attrs.Set(key, payload.Str(key))
		}
	}
	if payload.Num("time", 0) > 0 {
		attrs.Set("savedAt", num(float64(now)))
	}
	return attrs
}

// incomingElement is a private copy of v when it is a <tag> element.
func incomingElement(v any, tag string) *jsn.Object {
	if !save.Is(v, tag) {
		return nil
	}
	return jsn.AsObject(v).Clone()
}

// ensureState sets attrs on the <State> child, or inserts a new one at the front.
func ensureState(children *jsn.Array, attrs *jsn.Object) {
	state := save.Child(children, "State")
	if state == nil {
		state = save.Element("State", nil)
		children.PushFront(state)
	}
	for _, key := range attrs.Keys() {
		state.Set(key, attrs.Get(key))
	}
}

var hqSkins = []string{"HeadQuarter_01", "HeadQuarter_02", "HeadQuarter_03", "HeadQuarter_04"}

func defaultSkin(whose string) string {
	if whose == "1" {
		return "HeadQuarter_02"
	}
	return "HeadQuarter_01"
}

func setSkin(decoration *jsn.Object, sku string) {
	decoration.Set("currentSku", sku)
	rows := "1"
	if sku == "HeadQuarter_01" {
		rows = "0"
	}
	decoration.Set("shadowRows", rows)
}

func addMissingSkins(decoration *jsn.Object) {
	children := decoration.Children("Decoration")
	for _, sku := range hqSkins {
		if !slices.ContainsFunc(children.Items, func(v any) bool { return save.Is(v, "sku") && jsn.AsObject(v).Str("id") == sku }) {
			children.Push(save.Element("sku", nil, "id", sku))
		}
	}
}

func decorationOf(children *jsn.Array) *jsn.Object {
	return save.Child(save.Child(children, "Decorations").Array("Decorations"), "Decoration")
}

// ensureDecorations makes sure the headquarter children hold decorations with a valid skin.
func ensureDecorations(children *jsn.Array, whose string) {
	d := decorationOf(children)
	if d == nil {
		children.Push(save.HeadQuarterDecorations(defaultSkin(whose)))
		return
	}
	sku := d.Str("currentSku")
	if !slices.Contains(hqSkins, sku) {
		sku = defaultSkin(whose)
	}
	setSkin(d, sku)
	addMissingSkins(d)
}

// setPlayerHQSkin reports whether the skin of the player's headquarter changed.
func setPlayerHQSkin(universe *jsn.Object, skin string) bool {
	if !slices.Contains(hqSkins, skin) {
		return false
	}
	for _, v := range save.Company(universe, "whose", "0").Array("Company").List() {
		item := jsn.AsObject(v)
		if !save.Is(v, "Item") || item.Str("sku") != "HeadQuarter" {
			continue
		}
		children := item.Children("Item")
		ensureDecorations(children, "0")
		d := decorationOf(children)
		if d == nil {
			return false
		}
		if d.Str("currentSku") == skin {
			addMissingSkins(d)
			return false
		}
		setSkin(d, skin)
		addMissingSkins(d)
		return true
	}
	return false
}

// newItem is a new <Item> element for a payload, placed in company.
func newItem(payload, company *jsn.Object) *jsn.Object {
	sku := payload.Str("sku")
	var children []any
	if sku == "HeadQuarter" {
		children = []any{save.Element("State", nil, "id", "4"), save.HeadQuarterDecorations(defaultSkin(company.StrOr("whose", "0")))}
	} else {
		children = []any{save.Element("State", nil, "id", payload.StrOr("state", "5"))}
	}
	return save.Element("Item", children,
		"sid", payload.Str("sid"), "csid", company.StrOr("sid", payload.StrOr("csid", "1")), "sku", sku,
		"x", payload.StrOr("x", "0"), "y", payload.StrOr("y", "0"), "isSuspended", payload.StrOr("isSuspended", "0"))
}

// itemSignature changes when anything persistent about an item changes.
func itemSignature(item *jsn.Object) string {
	state := save.State(item)
	keys := state.Keys()
	slices.Sort(keys)
	record := jsn.Obj()
	for _, key := range keys {
		switch v := state.Get(key).(type) {
		case nil, *jsn.Object, *jsn.Array:
		default:
			record.Set(key, jsn.String(v))
		}
	}
	sig := jsn.Obj()
	for _, key := range []string{"sid", "csid", "sku", "x", "y", "isSuspended"} {
		v := item.Get(key)
		if jsn.Nullish(v) {
			v = ""
		}
		sig.Set(key, v)
	}
	sig.Set("state", record)
	return jsn.Text(sig)
}

func nonEmptyString(o *jsn.Object, key string) string {
	v, _ := o.Get(key).(string)
	return v
}

func loadWonderIncome(r *rules.Rules) map[string]float64 {
	m := map[string]float64{}
	for _, d := range r.Definitions("wonderDefinitions.xml") {
		if d["subtype"] == "incomeMultiplier" && d["target"] == "Houses" {
			m[d["sku"]] = jsn.OrZero(math.Trunc(d.Num("incomeValue")))
		}
	}
	return m
}

// doubleRentChance sums the bonus of the player's fully built (state 5) income wonders.
func (s *Service) doubleRentChance(universe *jsn.Object) float64 {
	total := 0.0
	for _, c := range save.World(universe).List() {
		company := jsn.AsObject(c)
		if company.Str("whose") != "0" {
			continue
		}
		for _, v := range company.Array("Company").List() {
			item := jsn.AsObject(v)
			if value, ok := s.wonderIncome[item.Str("sku")]; ok && save.State(item).Str("id") == "5" {
				total += value
			}
		}
	}
	return total
}

// rollDoubleRent runs when a house rent is collected (state 5 -> 1/14): the client's doubleRent parameter consumes a
// pending prize; without one, a 0-99 roll against the wonder bonus may award the next.
func (s *Service) rollDoubleRent(user int64, universe *jsn.Object, sku string, payload *jsn.Object, previousID, previousMode string) bool {
	mode := payload.Str("mode")
	if !save.IsHouse(sku) || previousID == "0" || previousMode != "5" || (mode != "1" && mode != "14") {
		return false
	}
	if present(payload, "doubleRent") {
		s.doubleRent[user] = false
	}
	if s.doubleRent[user] {
		return false
	}
	hit := math.Floor(s.random()*100) < s.doubleRentChance(universe)
	s.doubleRent[user] = hit
	return hit
}

func (s *Service) updateItem(user int64, payload *jsn.Object) []reply {
	universe := s.get(user, store.Universe)
	action := strings.ToLower(payload.Str("action"))
	sid := payload.Str("sid")
	incoming := incomingElement(payload.Get("item"), "Item")
	security := jsn.AsObject(payload.Get("security"))
	if sid == "" {
		return nil
	}
	s.applyStorageEffects(user, payload, action, incoming)
	if action == "new_mode" && present(payload, "upgradeType") {
		s.removeAppliedUpgrades(user, sid)
	}

	oldCompany, index := save.FindItem(universe, sid)
	var existing *jsn.Object
	if oldCompany != nil {
		existing = jsn.AsObject(oldCompany.Array("Company").Items[index])
	}
	// Read before editing: the stored item is edited in place.
	before := ""
	if existing != nil {
		before = itemSignature(existing)
	}
	previousMode, previousID := save.State(existing).Str("mode"), save.State(existing).Str("id")

	if strings.Contains(action, "destroy") || strings.Contains(action, "sell") || strings.Contains(action, "remove") {
		if existing != nil {
			applySecurityFallback(save.Profile(universe), security)
			oldCompany.Array("Company").Remove(index)
			s.put(user, store.Universe, universe)
		}
		return nil
	}

	var company *jsn.Object
	csid := payload.StrOr("csid", "")
	if incoming != nil {
		csid = incoming.StrOr("csid", csid)
	}
	if csid != "" {
		company = save.Company(universe, "sid", csid)
	}
	if company == nil && present(payload, "whose") {
		company = save.Company(universe, "whose", payload.Str("whose"))
	}
	if company == nil && existing == nil {
		company = save.Company(universe, "whose", "0")
	}
	if company == nil {
		company = oldCompany
	}
	if company == nil {
		return nil
	}

	item := incoming
	if item == nil {
		item = existing
	}
	if item == nil {
		item = newItem(payload, company)
	}
	move := existing != nil && oldCompany.Str("sid") != company.Str("sid")

	if sku := cmp.Or(nonEmptyString(payload, "sku"), nonEmptyString(incoming, "sku"), nonEmptyString(existing, "sku")); sku != "" {
		item.Set("sku", sku)
	}
	for _, key := range []string{"x", "y", "isSuspended"} {
		_, isString := item.Get(key).(string)
		switch {
		case present(payload, key):
			item.Set(key, payload.Str(key))
		case present(incoming, key):
			item.Set(key, incoming.Str(key))
		case !isString:
			item.Set(key, "0")
		}
	}
	item.Set("sid", sid)
	item.Set("csid", company.StrOr("sid", payload.StrOr("csid", "1")))

	hasState := save.State(item) != nil
	children := item.Children("Item")
	switch {
	case item.Get("sku") == "HeadQuarter":
		ensureState(children, jsn.Obj("id", "4"))
		ensureDecorations(children, company.StrOr("whose", "0"))
	case hasStateMutation(payload):
		attrs := stateAttributes(payload, s.now())
		if !attrs.Has("id") && !hasState {
			attrs.Set("id", "5")
		}
		ensureState(children, attrs)
	case !hasState:
		ensureState(children, jsn.Obj("id", "5"))
	}

	if action == "buy_crew" {
		addCrew(save.ChildOrNew(children, "Crew"), payload.Str("position"))
	}

	switch {
	case existing != nil && !move:
		oldCompany.Array("Company").Items[index] = item
	case existing != nil:
		oldCompany.Array("Company").Remove(index)
		fallthrough
	default:
		company.Children("Company").Push(item)
	}

	sku := item.Str("sku")
	doubleRent := s.rollDoubleRent(user, universe, sku, payload, previousID, previousMode)
	now := s.now()
	if state := save.State(item); state.Str("id") == "0" {
		save.NormalizeConstruction(state, now)
	}
	out := s.projectCollectibleDrop(user, item, payload)
	// Writes to the universe made by the reward are overwritten below, as the original server did.
	if group := s.itemRewardGroup(payload, item); group != "" {
		s.applyReward(user, jsn.Obj("sku", group))
	}
	if state := save.State(item); state != nil && save.IsHouse(item.Str("sku")) && state.Str("id") != "0" {
		if mode := state.Str("mode"); mode != "14" && mode != "15" {
			save.NormalizeRent(s.rules, item.Array("Item"), now)
		}
	}
	if existing == nil || action == "buy_crew" || before != itemSignature(item) {
		applySecurityFallback(save.Profile(universe), security)
	}
	s.put(user, store.Universe, universe)
	if doubleRent {
		out = append(out, reply{"doubleRent", "Houses"})
	}
	return out
}

// addCrew persists <Crew ids bought/> on the item; the original server had no handler for it.
func addCrew(crew *jsn.Object, positions string) {
	var bought []string
	add := func(v string) {
		if v != "" && !slices.Contains(bought, v) {
			bought = append(bought, v)
		}
	}
	for _, v := range strings.Split(crew.Str("bought"), ",") {
		add(v)
	}
	for _, v := range strings.Split(positions, ",") {
		if v = strings.TrimSpace(v); strings.Trim(v, "0123456789") == "" {
			add(v)
		}
	}
	slices.SortStableFunc(bought, func(a, b string) int {
		x, y := jsn.ParseNumber(a), jsn.ParseNumber(b)
		if x < y {
			return -1
		} else if x > y {
			return 1
		}
		return 0
	})
	crew.Set("bought", strings.Join(bought, ","))
	crew.Set("ids", crew.Str("ids"))
}

// applyStorageEffects consumes a stored item on a placement from storage, and a stored "move" on a free move.
func (s *Service) applyStorageEffects(user int64, payload *jsn.Object, action string, incoming *jsn.Object) {
	sku := ""
	switch {
	case action == "new_item" && nonEmptyString(payload, "storage") != "":
		sku = cmp.Or(nonEmptyString(payload, "sku"), nonEmptyString(incoming, "sku"))
	case action == "move" && payload.Str("freeMove") != "":
		sku = "move"
	}
	if sku == "" {
		return
	}
	storage := s.get(user, store.Storage)
	if adjustStorage(storage, sku, -1) {
		s.put(user, store.Storage, storage)
	}
}
