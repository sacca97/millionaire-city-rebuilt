package game

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"unicode/utf16"

	"mcity/jsn"
	"mcity/rules"
	"mcity/save"
	"mcity/store"
)

const (
	maxCollectibleUnits = 99
	maxAsked            = 5
)

// Drop chance in percent by the income hours of the rent contract.
var chanceByHours = map[float64]float64{
	0.05: 1.25, 0.5: 2.5, 1: 3.75, 2: 5.625, 4: 3.75, 8: 6.6667, 12: 12.0833, 18: 14.5833, 24: 20.8333, 48: 13.75, 72: 13.75,
}

type rewardGroup struct{ reward, kind string }

type collectibleRules struct {
	contractGroup map[string]string   // by item sku
	byContract    map[string][]string // collectible skus by contract group
	groups        map[string]rewardGroup
	planes, hqs   map[string]string   // reward sku by group
	tradeIn       map[string][]string // members of the tradeable groups
	unlockLevel   float64
}

func loadCollectibleRules(r *rules.Rules) collectibleRules {
	c := collectibleRules{
		contractGroup: map[string]string{}, byContract: map[string][]string{}, groups: map[string]rewardGroup{},
		planes: map[string]string{}, hqs: map[string]string{}, tradeIn: map[string][]string{},
		unlockLevel: float64(int(r.Setting("collectibleUnlockLevel", 6))),
	}
	for _, d := range r.Definitions("itemDefinitions.xml") {
		if sku, group := d.Trim("sku"), d.Trim("contractsTypeSku"); sku != "" && group != "" {
			c.contractGroup[sku] = group
		}
	}
	kinds := map[string]string{}
	for _, d := range r.Definitions("collectiblesRewardDefinitions.xml") {
		if sku, kind := d.Trim("sku"), strings.ToLower(d.Trim("rewardType")); sku != "" && kind != "" {
			kinds[sku] = kind
		}
	}
	available := r.CollectibleGroups()
	for sku, d := range available {
		reward, kind := d.Trim("reward"), strings.ToLower(d.Trim("rewardType"))
		c.groups[sku] = rewardGroup{reward, kind}
		switch cmp.Or(kinds[reward], kind) {
		case "plane":
			c.planes[sku] = reward
		case "hq":
			c.hqs[sku] = reward
		}
	}
	defs := r.Definitions("collectiblesDefinitions.xml")
	for _, d := range defs {
		sku, collection := d.Trim("sku"), d.Trim("collection")
		if _, ok := available[collection]; !ok || sku == "" {
			continue
		}
		for _, group := range strings.Split(d["contracsGroupList"], ",") {
			if group = jsn.Trim(group); group != "" {
				c.byContract[group] = append(c.byContract[group], sku)
			}
		}
	}
	for _, g := range r.Definitions("collectiblesGroupsDefinitions.xml") {
		if g["tradein"] != "1" {
			continue
		}
		for _, d := range defs {
			if d["collection"] == g["sku"] {
				c.tradeIn[g["sku"]] = append(c.tradeIn[g["sku"]], d["sku"])
			}
		}
	}
	return c
}

func (s *Service) dropChance(contract string) float64 {
	return chanceByHours[s.rules.ContractHours[contract]] / 100
}

func (s *Service) collectiblesUnlocked(profile *jsn.Object) bool {
	return s.rules.ProfileLevel(profile) >= s.collectibles.unlockLevel
}

// ---- documents ----

func ensureAttr(list *jsn.Array, tag, attr string) bool {
	e := save.Child(list, tag)
	if e == nil {
		list.Push(save.Element(tag, nil, attr, ""))
		return true
	}
	if _, ok := e.Get(attr).(string); !ok {
		e.Set(attr, "")
		return true
	}
	return false
}

func normalizeCollectibles(doc *jsn.Object) bool {
	changed := doc.Array("collectiblesList") == nil
	if changed {
		doc.Set("collectiblesList", jsn.Arr())
	}
	list := doc.Array("collectiblesList")
	for _, e := range [][2]string{{"Objects", "skus"}, {"Rewards", "skus"}, {"Pending", "tupla"}} {
		changed = ensureAttr(list, e[0], e[1]) || changed
	}
	return changed
}

func normalizePending(doc *jsn.Object) bool {
	if doc.Array("collectiblePendingList") != nil {
		return false
	}
	doc.Set("collectiblePendingList", jsn.Arr())
	return true
}

func (s *Service) collectiblesDoc(user int64) *jsn.Object {
	doc := s.get(user, store.Collectibles)
	if normalizeCollectibles(doc) {
		s.put(user, store.Collectibles, doc)
	}
	return doc
}

func (s *Service) pendingDoc(user int64) *jsn.Object {
	doc := s.get(user, store.CollectiblePending)
	if normalizePending(doc) {
		s.put(user, store.CollectiblePending, doc)
	}
	return doc
}

type collection struct {
	counts  map[string]float64 // owned units by sku
	rewards save.Set           // claimed groups
	pending map[string]string  // dropped, not yet picked up: house sid -> sku
}

func trimmedParts(text string) []string {
	var out []string
	for _, part := range strings.Split(text, ",") {
		if part = jsn.Trim(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func readCollection(doc *jsn.Object) collection {
	normalizeCollectibles(doc)
	list := doc.Array("collectiblesList")
	c := collection{map[string]float64{}, save.Set{}, map[string]string{}}
	for _, part := range trimmedParts(save.Child(list, "Objects").Str("skus")) {
		fields := strings.Split(part, ":")
		count := 1.0
		if len(fields) > 1 {
			count = jsn.ParseNumber(fields[1])
		}
		if fields[0] != "" && jsn.Finite(count) && count > 0 {
			c.counts[fields[0]] = count
		}
	}
	for _, sku := range trimmedParts(save.Child(list, "Rewards").Str("skus")) {
		c.rewards[sku] = true
	}
	for _, part := range trimmedParts(save.Child(list, "Pending").Str("tupla")) {
		if sid, sku, ok := strings.Cut(part, ":"); ok && sid != "" && sku != "" {
			c.pending[sid] = sku
		}
	}
	return c
}

func writeCollection(doc *jsn.Object, c collection) {
	normalizeCollectibles(doc)
	list := doc.Array("collectiblesList")
	var counts, pending []string
	for _, sku := range slices.SortedFunc(maps.Keys(c.counts), localeCompare) {
		switch n := c.counts[sku]; {
		case !jsn.Finite(n) || n <= 0:
		case n == 1:
			counts = append(counts, sku)
		default:
			counts = append(counts, sku+":"+num(n))
		}
	}
	for _, sid := range slices.SortedFunc(maps.Keys(c.pending), localeCompare) {
		pending = append(pending, sid+":"+c.pending[sid])
	}
	save.ChildOrNew(list, "Objects").Set("skus", strings.Join(counts, ","))
	save.ChildOrNew(list, "Rewards").Set("skus", c.rewards.String())
	save.ChildOrNew(list, "Pending").Set("tupla", strings.Join(pending, ","))
}

func (s *Service) putCollection(user int64, doc *jsn.Object, c collection) {
	writeCollection(doc, c)
	s.put(user, store.Collectibles, doc)
}

func removeFriendCollectible(doc *jsn.Object, extID, sku string) bool {
	normalizePending(doc)
	list := doc.Array("collectiblePendingList")
	i := slices.IndexFunc(list.Items, func(v any) bool {
		e := jsn.AsObject(v)
		return save.Is(v, "item") && e.Str("extId") == extID && e.Str("sku") == sku
	})
	if i >= 0 {
		list.Remove(i)
	}
	return i >= 0
}

func (s *Service) dropFriendCollectible(user int64, extID, sku string) {
	doc := s.pendingDoc(user)
	if removeFriendCollectible(doc, extID, sku) {
		s.put(user, store.CollectiblePending, doc)
	}
}

// ---- house drops ----

func setRentState(state *jsn.Object, mode string) {
	state.Set("id", "1")
	state.Set("mode", mode)
	state.Set("time", "0")
	for _, key := range []string{"contractSku", "contractGroupSku", "savedAt", "accelerated", "doubleRent"} {
		state.Delete(key)
	}
}

// projectPendingCollectibles shows the houses with a waiting collectible in mode 14.
func projectPendingCollectibles(universe, doc *jsn.Object) {
	pending := readCollection(doc).pending
	for _, v := range save.Company(universe, "whose", "0").Array("Company").List() {
		item := jsn.AsObject(v)
		if _, ok := pending[item.Str("sid")]; !ok || !save.Is(v, "Item") || !save.IsHouse(item.Str("sku")) {
			continue
		}
		state := save.State(item)
		if state == nil {
			state = save.Element("State", nil, "id", "1", "mode", "1", "time", "0")
			item.Array("Item").PushFront(state)
		}
		if mode := state.StrOr("mode", "1"); mode != "5" && mode != "6" {
			setRentState(state, "14")
		}
	}
}

func isAwardMutation(payload, state *jsn.Object) bool {
	action := strings.ToLower(payload.Str("action"))
	return (action == "new_mode" || action == "new_state") && state.Str("id") == "1" && state.Str("mode") == "5"
}

func stringHash(text string) int32 {
	hash := int32(17)
	for _, unit := range utf16.Encode([]rune(text)) {
		hash = hash*31 + int32(unit)
	}
	return hash
}

// shouldDrop replaces the original's random roll with a hash of the rent cycle, so that it is idempotent.
func (s *Service) shouldDrop(item, state *jsn.Object) bool {
	parts := []string{jsn.Trim(item.Str("sid")), jsn.Trim(item.Str("sku")), jsn.Trim(state.Str("contractSku")), jsn.Trim(state.Str("savedAt"))}
	if slices.Contains(parts, "") {
		return false
	}
	roll := int64(stringHash(strings.Join(parts, ":")))
	return float64(max(roll, -roll)%100_000)/100_000 <= s.dropChance(parts[2])
}

// pickCollectible chooses the rarest collectible of the house's contract group ("" when there is none).
func (s *Service) pickCollectible(itemSku, sid string, c collection) string {
	candidates := s.collectibles.byContract[s.collectibles.contractGroup[itemSku]]
	if len(candidates) == 0 {
		return ""
	}
	held := map[string]float64{}
	maps.Copy(held, c.counts)
	for _, sku := range c.pending {
		held[sku]++
	}
	return slices.MinFunc(candidates, func(a, b string) int {
		return cmp.Or(cmp.Compare(held[a], held[b]), cmp.Compare(stringHash(sid+":"+a), stringHash(sid+":"+b)), localeCompare(a, b))
	})
}

// projectCollectibleDrop may drop a collectible on a collected house rent.
func (s *Service) projectCollectibleDrop(user int64, item, payload *jsn.Object) []reply {
	sku, sid := item.Str("sku"), item.Str("sid")
	state := save.State(item)
	if state == nil || !save.IsHouse(sku) {
		return nil
	}
	if mode := state.Str("mode"); mode == "14" || mode == "15" {
		setRentState(state, "1")
		return nil
	}
	if !isAwardMutation(payload, state) || !s.collectiblesUnlocked(save.Profile(s.get(user, store.Universe))) {
		return nil
	}
	doc := s.collectiblesDoc(user)
	c := readCollection(doc)
	if _, waiting := c.pending[sid]; sid == "" || waiting || !s.shouldDrop(item, state) {
		return nil
	}
	drop := s.pickCollectible(sku, sid, c)
	if drop == "" {
		return nil
	}
	c.pending[sid] = drop
	s.putCollection(user, doc, c)
	return []reply{{"update_item", jsn.Obj("action", "give_collectible", "sid", sid, "sku", drop)}}
}

// itemRewardGroup is the collectible group whose item reward this mutation places, or "".
func (s *Service) itemRewardGroup(payload, item *jsn.Object) string {
	group := jsn.Trim(payload.Str("collectible"))
	def, ok := s.collectibles.groups[group]
	if sku := jsn.Trim(item.Str("sku")); group == "" || !ok || def.kind != "item" || (sku != "" && sku != def.reward) {
		return ""
	}
	return group
}

// ---- commands ----

func (s *Service) collectiblesList(user int64, _ string, _ any) []reply {
	return one(save.ForClient(s.collectiblesDoc(user)))
}

func (s *Service) collectiblePendingList(user int64, _ string, _ any) []reply {
	return one(save.ForClient(s.pendingDoc(user)))
}

func (s *Service) keepCollectible(user int64, payload *jsn.Object) {
	sid, sku := payload.Str("sid"), payload.Str("sku")
	if sid == "" || sku == "" {
		return
	}
	doc := s.collectiblesDoc(user)
	c := readCollection(doc)
	if ext, friend := strings.CutPrefix(sid, "f"); friend {
		s.dropFriendCollectible(user, ext, sku)
	} else {
		delete(c.pending, sid)
	}
	if c.counts[sku] < maxCollectibleUnits {
		c.counts[sku]++
	}
	s.putCollection(user, doc, c)
}

func (s *Service) buyCollectible(user int64, payload *jsn.Object) {
	sku := payload.Str("sku")
	if sku == "" {
		return
	}
	doc := s.collectiblesDoc(user)
	c := readCollection(doc)
	if c.counts[sku] >= maxCollectibleUnits {
		return
	}
	c.counts[sku]++
	s.putCollection(user, doc, c)
}

func (s *Service) sellCollectible(user int64, payload *jsn.Object) {
	sid, sku := payload.Str("sid"), payload.Str("sku")
	if ext, friend := strings.CutPrefix(sid, "f"); friend {
		s.dropFriendCollectible(user, ext, sku)
		return
	}
	doc := s.collectiblesDoc(user)
	c := readCollection(doc)
	if _, ok := c.pending[sid]; ok {
		delete(c.pending, sid)
		s.putCollection(user, doc, c)
	}
}

func (s *Service) sendCollectible(user int64, payload *jsn.Object) {
	sid, sku := payload.Str("sid"), payload.Str("sku")
	switch {
	case strings.HasPrefix(sid, "v"):
		doc := s.collectiblesDoc(user)
		c := readCollection(doc)
		if !(c.counts[sku] > 0) {
			return
		}
		if c.counts[sku] == 1 {
			delete(c.counts, sku)
		} else {
			c.counts[sku]--
		}
		s.putCollection(user, doc, c)
	case !strings.HasPrefix(sid, "f"):
		s.keepCollectible(user, payload)
	}
}

func (s *Service) askCollectible(user int64, payload *jsn.Object) {
	sku := payload.Str("sku")
	if sku == "" {
		return
	}
	doc := s.collectiblesDoc(user)
	doc.Set("asked", pushAsked(doc.Str("asked"), sku))
	s.put(user, store.Collectibles, doc)
}

// pushAsked keeps the last asked collectibles, newest first.
func pushAsked(asked, sku string) string {
	list := []string{sku}
	for _, e := range strings.Split(asked, ",") {
		if e != "" && e != sku {
			list = append(list, e)
		}
	}
	return strings.Join(list[:min(len(list), maxAsked)], ",")
}

// applyReward claims a group reward: tradeable groups consume one of each member.
func (s *Service) applyReward(user int64, payload *jsn.Object) {
	sku := payload.Str("sku")
	if sku == "" {
		return
	}
	doc := s.collectiblesDoc(user)
	c := readCollection(doc)
	members := s.collectibles.tradeIn[sku]
	if !c.rewards[sku] && !slices.ContainsFunc(members, func(m string) bool { return !(c.counts[m] > 0) }) {
		for _, m := range members {
			if c.counts[m]-1 <= 0 {
				delete(c.counts, m)
			} else {
				c.counts[m]--
			}
		}
	}
	c.rewards[sku] = true
	s.putCollection(user, doc, c)

	plane, hasPlane := s.collectibles.planes[sku]
	skin, hasSkin := s.collectibles.hqs[sku]
	if !hasPlane && !hasSkin {
		return
	}
	universe := s.get(user, store.Universe)
	changed := false
	if profile := save.Profile(universe); hasPlane && profile != nil {
		changed = profile.Update("planeSku", plane)
	}
	if hasSkin {
		changed = setPlayerHQSkin(universe, skin) || changed
	}
	if changed {
		s.put(user, store.Universe, universe)
	}
}

func (s *Service) collectibleCommand(user int64, name string, dat any) []reply {
	payload := jsn.AsObject(dat)
	action := strings.ToUpper(payload.Str("action"))
	if name == "ask_collectible" || action == "ASK" {
		s.askCollectible(user, payload)
	}
	if name == "update_collectible" {
		switch action {
		case "KEEP":
			s.keepCollectible(user, payload)
		case "BUY":
			s.buyCollectible(user, payload)
		case "SELL":
			s.sellCollectible(user, payload)
		case "GET_REWARD":
			s.applyReward(user, payload)
		case "SEND":
			s.sendCollectible(user, payload)
		}
	}
	if security := jsn.AsObject(payload.Get("security")); hasSecuritySnapshot(security) {
		universe := s.get(user, store.Universe)
		if profile := save.Profile(universe); profile != nil {
			applySecurityFallback(profile, security)
			s.put(user, store.Universe, universe)
		}
	}
	s.bumpSync(user)
	if payload != nil {
		echo := payload.Clone()
		echo.Set("success", "true")
		dat = echo
	}
	return one(dat)
}
