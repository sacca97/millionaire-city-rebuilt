// Package rules reads the original game rules (assets/.../Datas/rules/*.xml) once at start-up.
package rules

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mcity/jsn"
)

// Attrs are the attributes of one XML definition.
type Attrs map[string]string

// Num is Number(attrs[key]): NaN when the attribute is missing.
func (a Attrs) Num(key string) float64 {
	if v, ok := a[key]; ok {
		return jsn.ParseNumber(v)
	}
	return math.NaN()
}

// Trim is the trimmed attribute, "" when missing.
func (a Attrs) Trim(key string) string { return strings.TrimSpace(a[key]) }

type GoldPackage struct{ Gold, FreeGold float64 }

type Rules struct {
	dir       string // .../Datas
	itemFiles map[string]bool

	Settings       Attrs
	CashToCoins    float64
	GoldPackages   map[string]GoldPackage // by fbcredits item_id
	LevelXP        []float64              // experience needed for each level, ascending
	ContractHours  map[string]float64     // income time by contract sku
	AbandonMinMs   float64
	AbandonPercent float64
	Missions       []Attrs
}

// DataDir is the Datas folder of the archived game below a workspace root.
func DataDir(workspace string) string {
	return filepath.Join(workspace, "assets", "dchoc1-a.akamaihd.net", "0.501", "mcity", "Datas")
}

// Load reads the rules below dataDir (see DataDir). A missing file leaves the defaults.
func Load(dataDir string) *Rules {
	r := &Rules{dir: dataDir, itemFiles: map[string]bool{}, Settings: Attrs{}, GoldPackages: map[string]GoldPackage{}, ContractHours: map[string]float64{}}
	entries, _ := os.ReadDir(filepath.Join(dataDir, "Assets", "items"))
	for _, e := range entries {
		if e.Type().IsRegular() {
			r.itemFiles[strings.ToLower(e.Name())] = true
		}
	}
	if defs := r.Definitions("settings.xml"); len(defs) > 0 {
		r.Settings = defs[0]
	}
	r.CashToCoins = math.Floor(r.Setting("cashToCoins", 60000))
	r.AbandonMinMs = r.Setting("abandonMinTime", 60) * 60_000
	r.AbandonPercent = r.Setting("abandonTimePercentage", 100)
	for _, d := range r.Definitions("fbcredits.xml") {
		if id := d.Trim("item_id"); id != "" {
			whole := func(key string) float64 { return math.Max(0, math.Floor(jsn.OrZero(d.Num(key)))) }
			r.GoldPackages[id] = GoldPackage{whole("gold"), whole("freeGold")}
		}
	}
	for _, d := range r.elements("XPTable.xml", levelTag) {
		if xp := d.Num("xpneed"); jsn.Finite(xp) {
			r.LevelXP = append(r.LevelXP, xp)
		}
	}
	for _, d := range r.Definitions("contracts.xml") {
		r.ContractHours[d.Trim("sku")] = d.Num("incomeTime")
	}
	r.Missions = r.Definitions("missionDefinitions.xml")
	return r
}

// Setting is a positive number of settings.xml, or def.
func (r *Rules) Setting(key string, def float64) float64 {
	if v := r.Settings.Num(key); jsn.Finite(v) && v > 0 {
		return v
	}
	return def
}

// ContractMs is the income time of a contract, 0 when unknown.
func (r *Rules) ContractMs(sku string) float64 {
	if h := r.ContractHours[sku]; h > 0 {
		return math.Round(h * 3_600_000)
	}
	return 0
}

// Level is the player level for an amount of experience (at least 1).
func (r *Rules) Level(exp float64) float64 {
	level := 1
	for i, need := range r.LevelXP {
		if exp >= need {
			level = i + 1
		}
	}
	return float64(level)
}

// ProfileLevel is the explicit level attribute of a profile, or the level of its experience.
func (r *Rules) ProfileLevel(profile *jsn.Object) float64 {
	if level := profile.Num("level", 0); jsn.Finite(level) && level >= 1 {
		return math.Floor(level)
	}
	return r.Level(profile.Num("exp", 0))
}

// ---- XML ----

var (
	DefinitionTag = regexp.MustCompile(`<Definition\b([^>]*)/>`)
	levelTag      = regexp.MustCompile(`<level\b([^>]*)/>`)
	attribute     = regexp.MustCompile(`([A-Za-z0-9_]+)="([^"]*)"`)
)

func ParseAttrs(text string) Attrs {
	attrs := Attrs{}
	for _, m := range attribute.FindAllStringSubmatch(text, -1) {
		attrs[m[1]] = m[2]
	}
	return attrs
}

// Text is the content of a rules file, "" when it is missing.
func (r *Rules) Text(file string) string {
	b, _ := os.ReadFile(filepath.Join(r.dir, "rules", file))
	return string(b)
}

// Definitions are the attributes of every <Definition .../> of a rules file, in file order.
func (r *Rules) Definitions(file string) []Attrs { return r.elements(file, DefinitionTag) }

func (r *Rules) elements(file string, tag *regexp.Regexp) []Attrs {
	var out []Attrs
	for _, m := range tag.FindAllStringSubmatch(r.Text(file), -1) {
		out = append(out, ParseAttrs(m[1]))
	}
	return out
}

// ---- availability: some item art was never archived, so those items are hidden ----

// ItemAvailable reports whether the art of an item exists; advisor items have one file per advisor.
func (r *Rules) ItemAvailable(sku string, advisor bool) bool {
	has := func(name string) bool { return r.itemFiles[strings.ToLower(name)+".swf"] }
	return has(sku) || (advisor && has(sku+"_Cindy") && has(sku+"_Ronald"))
}

// CollectibleGroups are the definitions of collectiblesGroupsDefinitions.xml whose item reward has art, by sku.
func (r *Rules) CollectibleGroups() map[string]Attrs {
	advisor := map[string]bool{}
	for _, d := range r.Definitions("itemDefinitions.xml") {
		if _, ok := d["useAdvisor"]; ok {
			advisor[d.Trim("sku")] = true
		}
	}
	groups := map[string]Attrs{}
	for _, d := range r.Definitions("collectiblesGroupsDefinitions.xml") {
		sku, reward := d.Trim("sku"), d.Trim("reward")
		if sku == "" || reward == "" || (strings.EqualFold(d.Trim("rewardType"), "item") && !r.ItemAvailable(reward, advisor[reward])) {
			continue
		}
		groups[sku] = d
	}
	return groups
}
