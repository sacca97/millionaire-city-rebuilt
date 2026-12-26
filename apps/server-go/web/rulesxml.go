package web

import (
	"regexp"
	"slices"
	"strings"

	"mcity/rules"
)

// Items given only as rewards: the shop must offer them for free.
var rewardOnlyItems = []string{"commerce_vip"}

var (
	limitedAttribute = regexp.MustCompile(`\s+(?:expireTime|releaseTime|unitsAmount)="[^"]*"`)
	shopTabAttribute = regexp.MustCompile(`(\s+shopTab=")[^"]*(")`)
	wholeShopTab     = regexp.MustCompile(`\s+shopTab="[^"]*"`)
	freeGift         = regexp.MustCompile(`(\s+freeGift=")[^"]*(")`)
)

// patchedRules is a rules file without the entries whose art is missing, "" for files served as they are.
func (a *app) patchedRules(file string) string {
	if v, ok := a.patched.Load(file); ok {
		return v.(string)
	}
	var keep func(d rules.Attrs, raw string) (string, bool)
	switch file {
	case "commerceDefinitions.xml", "decorationDefinitions.xml", "itemDefinitions.xml", "wonderDefinitions.xml":
		keep = a.patchItem
	case "collectiblesDefinitions.xml", "collectiblesGroupsDefinitions.xml", "collectiblesRewardDefinitions.xml":
		groups := a.rules.CollectibleGroups()
		rewards := map[string]bool{}
		for _, g := range groups {
			rewards[g.Trim("reward")] = true
		}
		keep = func(d rules.Attrs, raw string) (string, bool) {
			switch file {
			case "collectiblesDefinitions.xml":
				_, ok := groups[d.Trim("collection")]
				return raw, ok
			case "collectiblesGroupsDefinitions.xml":
				_, ok := groups[d.Trim("sku")]
				return raw, ok
			}
			return raw, rewards[d.Trim("sku")]
		}
	default:
		return ""
	}
	xml := rules.DefinitionTag.ReplaceAllStringFunc(a.rules.Text(file), func(tag string) string {
		raw := rules.DefinitionTag.FindStringSubmatch(tag)[1]
		d := rules.ParseAttrs(raw)
		if d.Trim("sku") == "" {
			return tag
		}
		patched, ok := keep(d, raw)
		if !ok {
			return ""
		}
		return "<Definition" + patched + "/>"
	})
	if xml != "" {
		a.patched.Store(file, xml)
	}
	return xml
}

// patchItem drops unavailable items and makes limited-time ones permanent.
func (a *app) patchItem(d rules.Attrs, raw string) (string, bool) {
	sku := d.Trim("sku")
	_, advisor := d["useAdvisor"]
	if !a.rules.ItemAvailable(sku, advisor) {
		return "", false
	}
	var tabs []string
	limEd := false
	for _, tab := range strings.Split(d["shopTab"], ",") {
		switch tab = strings.TrimSpace(tab); tab {
		case "limEd":
			limEd = true
		case "":
		default:
			tabs = append(tabs, tab)
		}
	}
	if limEd || d["expireTime"] != "" || d["releaseTime"] != "" {
		raw = limitedAttribute.ReplaceAllString(raw, "")
		switch {
		case d["shopTab"] == "":
		case len(tabs) == 0:
			raw = wholeShopTab.ReplaceAllString(raw, "")
		default:
			raw = shopTabAttribute.ReplaceAllString(raw, "${1}"+strings.Join(tabs, ",")+"${2}")
		}
	}
	if slices.Contains(rewardOnlyItems, sku) {
		if freeGift.MatchString(raw) {
			raw = freeGift.ReplaceAllString(raw, "${1}1${2}")
		} else {
			raw += ` freeGift="1"`
		}
	}
	return raw, true
}
