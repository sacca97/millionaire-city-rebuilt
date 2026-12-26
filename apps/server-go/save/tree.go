// Package save knows the save documents: the element tree, the fresh save, the NPC cities, and the repair of stored saves.
//
// Documents are XML written as JSON: an element is {"<Tag>": [children...], "attr": "value", ...}.
package save

import (
	"sort"
	"strings"

	"mcity/jsn"
)

const DefaultCityName = "Chocolate Fields"

// Element builds {tag: [children...], attributes...}; attrs are name, value pairs.
func Element(tag string, children []any, attrs ...string) *jsn.Object {
	o := jsn.Obj(tag, jsn.Arr(children...))
	for i := 0; i+1 < len(attrs); i += 2 {
		o.Set(attrs[i], attrs[i+1])
	}
	return o
}

// Is reports whether v is a <tag> element.
func Is(v any, tag string) bool { return jsn.AsObject(v).Array(tag) != nil }

// Child is the first <tag> element of a list, or nil.
func Child(list *jsn.Array, tag string) *jsn.Object {
	for _, v := range list.List() {
		if Is(v, tag) {
			return v.(*jsn.Object)
		}
	}
	return nil
}

// ChildOrNew is Child, appending an empty element when there is none.
func ChildOrNew(list *jsn.Array, tag string) *jsn.Object {
	if c := Child(list, tag); c != nil {
		return c
	}
	c := Element(tag, nil)
	list.Push(c)
	return c
}

// ReplaceChild puts entry in the place of the first <tag> element, or appends it.
func ReplaceChild(list *jsn.Array, tag string, entry *jsn.Object) {
	for i, v := range list.List() {
		if Is(v, tag) {
			list.Items[i] = entry
			return
		}
	}
	list.Push(entry)
}

// Profile is the player's <Profile> element of a universe document, or nil.
func Profile(universe *jsn.Object) *jsn.Object { return Child(universe.Array("universe"), "Profile") }

// World is the list of companies and the map of a universe document (nil when missing).
func World(universe *jsn.Object) *jsn.Array {
	return Child(universe.Array("universe"), "World").Array("World")
}

// Map is the <Map> element, or nil.
func Map(universe *jsn.Object) *jsn.Object { return Child(World(universe), "Map") }

// Company is the first <Company> whose attribute has this value, or nil: whose "0" is the player, "1" the rival.
func Company(universe *jsn.Object, attr, value string) *jsn.Object {
	for _, v := range World(universe).List() {
		if Is(v, "Company") && v.(*jsn.Object).Str(attr) == value {
			return v.(*jsn.Object)
		}
	}
	return nil
}

// FindItem is the first item with this sid over all companies: its company and its index in the company's children.
func FindItem(universe *jsn.Object, sid string) (company *jsn.Object, index int) {
	for _, c := range World(universe).List() {
		for i, v := range jsn.AsObject(c).Array("Company").List() {
			if Is(v, "Item") && v.(*jsn.Object).Str("sid") == sid {
				return c.(*jsn.Object), i
			}
		}
	}
	return nil, -1
}

// State is the <State> element of an item, or nil.
func State(item *jsn.Object) *jsn.Object { return Child(item.Array("Item"), "State") }

func IsHouse(sku string) bool { return strings.HasPrefix(sku, "houses_") || sku == "house_001" }

// Set is a set of strings stored as a comma separated attribute.
type Set map[string]bool

func ParseSet(text string) Set {
	s := Set{}
	for _, part := range strings.Split(text, ",") {
		if part != "" {
			s[part] = true
		}
	}
	return s
}

func (s Set) String() string {
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

// ChunkSet reads the chunk attribute of a <tag> child.
func ChunkSet(list *jsn.Array, tag string) Set { return ParseSet(Child(list, tag).Str("chunk")) }

// SetChunk writes the chunk attribute of a <tag> child, creating the element when missing.
func SetChunk(list *jsn.Array, tag, chunk string) { ChildOrNew(list, tag).Set("chunk", chunk) }

// Counts are the "sku/count" pairs of a chunk attribute.
type Counts map[string]float64

func ParseCounts(text string) Counts {
	c := Counts{}
	for _, part := range strings.Split(text, ",") {
		i := strings.LastIndexByte(part, '/')
		if i <= 0 {
			continue
		}
		if n := jsn.ParseNumber(part[i+1:]); jsn.Finite(n) {
			c[part[:i]] = n
		}
	}
	return c
}
