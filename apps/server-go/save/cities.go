package save

import (
	"fmt"
	"strings"
	"sync"

	"mcity/jsn"
)

// The computer players the client knows as advisors. 100 is Ronald, or Cindy when the player's boss is the other one.
const (
	advisorID = 100
	sheikID   = 101
)

var (
	ronaldLayout = sync.OnceValue(func() *jsn.Object { return mustLoad("ronaldLayout.json") })
	sheikLayout  = sync.OnceValue(func() *jsn.Object { return mustLoad("sheikLayout.json") })
)

type city struct {
	userID, extID, userName, cityName, value string
	plane, plots, terrain, roads             string
	items                                    []any
}

// NeighborCity is the city of a computer player, or nil for any other id.
func NeighborCity(userID, bossGenre float64) *jsn.Object {
	switch userID {
	case advisorID:
		c := city{userID: "100", extID: "npc-ronald", userName: "Ronald", cityName: DefaultCityName, value: "100000000", plane: "plane_03"}
		skin := "HeadQuarter_02"
		if bossGenre == 1 {
			c.extID, c.userName, c.value, skin = "npc-cindy", "Cindy", "115000000", "HeadQuarter_03"
		}
		return c.withLayout(ronaldLayout(), "RONALD", skin).document()
	case sheikID:
		c := city{userID: "101", extID: "npc-sheik", userName: "Sheik", cityName: "Sheik's City", value: "900000000", plane: "plane_04"}
		return c.withLayout(sheikLayout(), "SHEIK", "HeadQuarter_04").document()
	}
	return nil
}

// VisitorCity stands in for the city of a real player, which an offline game can't have: a finished tutorial and the HQ only.
func VisitorCity(userID float64) *jsn.Object {
	id := jsn.FormatNumber(userID)
	return city{userID: id, extID: "visitor-" + id, userName: "Neighbor", cityName: "Neighbor City", value: "1000000", plane: "plain",
		items: []any{headQuarter("1", "1", "-1", "-3", "HeadQuarter_01")}}.document()
}

func (c city) withLayout(layout *jsn.Object, name, hqSkin string) city {
	c.plots = layout.Str(name + "_PLOTS_TYPE")
	c.terrain = tiles(layout.Array(name + "_TERRAIN_RANGES"))
	c.roads = tiles(layout.Array(name + "_ROAD_RANGES"))
	for _, row := range layout.Array(name + "_LAYOUT_ITEMS").List() {
		c.items = append(c.items, layoutItem(row.(*jsn.Array).Items, hqSkin))
	}
	return c
}

// layoutItem reads a captured row: sid, sku, x, y, type, state and sometimes savedAt.
func layoutItem(row []any, hqSkin string) *jsn.Object {
	col := func(i int) string {
		if i < len(row) {
			return jsn.String(row[i])
		}
		return ""
	}
	if col(5) == "hq" {
		return headQuarter(col(0), "1", col(2), col(3), hqSkin)
	}
	var state *jsn.Object
	switch col(5) {
	case "built":
		state = Element("State", nil, "id", "5")
	case "waiting":
		state = Element("State", nil, "id", "1", "mode", "1", "time", "0")
	default:
		state = Element("State", nil, "id", "1", "mode", "4", "time", "180000")
		if savedAt := col(6); savedAt != "" {
			state.Set("savedAt", savedAt)
		}
	}
	item := newItem(col(0), "1", col(1), col(2), col(3), state)
	if kind := col(4); kind != "" {
		item.Set("type", kind)
	}
	return item
}

// tiles expands [y, first x, last x] rows to "x:y,x:y,...".
func tiles(ranges *jsn.Array) string {
	var out []string
	seen := map[string]bool{}
	for _, row := range ranges.List() {
		r := row.(*jsn.Array).Items
		y, last := int(jsn.ToNumber(r[0])), int(jsn.ToNumber(r[2]))
		for x := int(jsn.ToNumber(r[1])); x <= last; x++ {
			if tile := fmt.Sprintf("%d:%d", x, y); !seen[tile] {
				seen[tile] = true
				out = append(out, tile)
			}
		}
	}
	return strings.Join(out, ",")
}

func newItem(sid, companySid, sku, x, y string, children ...any) *jsn.Object {
	return Element("Item", children, "sid", sid, "csid", companySid, "sku", sku, "x", x, "y", y, "isSuspended", "0")
}

func headQuarter(sid, companySid, x, y, skin string) *jsn.Object {
	return newItem(sid, companySid, "HeadQuarter", x, y, Element("State", nil, "id", "4"), HeadQuarterDecorations(skin))
}

// HeadQuarterDecorations is the <Decorations> element of an HQ wearing this skin.
func HeadQuarterDecorations(skin string) *jsn.Object {
	shadow := "1"
	if skin == "HeadQuarter_01" {
		shadow = "0"
	}
	var skins []any
	for _, id := range []string{"HeadQuarter_01", "HeadQuarter_02", "HeadQuarter_03", "HeadQuarter_04"} {
		skins = append(skins, Element("sku", nil, "id", id))
	}
	return Element("Decorations", []any{Element("Decoration", skins, "type", "0", "currentSku", skin, "shadowRows", shadow)})
}

func (c city) document() *jsn.Object {
	profile := Element("Profile",
		[]any{Element("Missions", nil), Element("PollManager", nil), Element("Plots", nil, "type", c.plots)},
		"exp", "135629", "DCCoins", c.value, "DCCash", "0", "DCCashPaid", "0",
		"cityname", c.cityName, "cityNameCodes", EncodeCodes(c.cityName),
		"tutorialEnd", "1", "companyValue", c.value, "ranking", "1",
		"firstInvest", "0", "firstVisit", "0", "firstPartner", "0", "firstMission", "0",
		"newToolRev", "0", "checkmail", "0", "fourMillions", "1", "planeSku", c.plane, "flags", "",
		"investmentInMeTimeLeft", "-1", "investmentInMeUserId", "-1", "investmentInMeExtId", "-1",
		"userName", c.userName, "profileId", c.userID, "extId", c.extID, "advisorId", "100,101", "lang", "en_US")
	mine := Element("Company", c.items,
		"sid", "1", "wsid", "1", "whose", "0", "HQLevel", "3", "exp", "0", "DCCoins", c.value, "workers", "12")
	rival := Element("Company", nil,
		"sid", "2", "wsid", "1", "whose", "1", "HQLevel", "0", "exp", "0", "DCCoins", "0", "workers", "0")
	land := Element("Map",
		[]any{Element("Terrain", nil, "chunk", c.terrain), Element("Road", nil, "chunk", c.roads)}, "sid", "1", "wsid", "1")
	return Element("universe", []any{profile, Element("World", []any{mine, rival, land}, "sid", "1")})
}
