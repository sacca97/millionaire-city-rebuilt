// Package jsn holds JSON documents the way the save format needs them: object keys keep their order, numbers keep their
// exact text, and values convert to strings and numbers with JavaScript's rules (the save format was defined by a JS server).
//
// A value is one of: nil (JSON null), Undefined (a missing key), bool, Number, string, *Array or *Object.
// Arrays and objects are pointers, so a lookup returns the live node of the document.
package jsn

import "strconv"

type undefined struct{}

// Undefined is what Get returns for a missing key. JS treats it differently from null: Number(undefined) is NaN.
var Undefined any = undefined{}

// Number is the literal text of a JSON number.
type Number string

func (n Number) Float() float64 {
	f, _ := strconv.ParseFloat(string(n), 64) // out of range gives ±Inf, like JS
	return f
}

type Array struct{ Items []any }

type member struct {
	key string
	val any
}

type Object struct{ members []member }

// Obj builds an object from key, value pairs.
func Obj(pairs ...any) *Object {
	o := &Object{members: make([]member, 0, len(pairs)/2)}
	for i := 0; i+1 < len(pairs); i += 2 {
		o.Set(pairs[i].(string), pairs[i+1])
	}
	return o
}

func Arr(items ...any) *Array {
	a := &Array{Items: make([]any, len(items))}
	for i, v := range items {
		a.Items[i] = normalize(v)
	}
	return a
}

// normalize turns Go numbers into Number.
func normalize(v any) any {
	switch v := v.(type) {
	case int:
		return Number(strconv.Itoa(v))
	case int64:
		return Number(strconv.FormatInt(v, 10))
	case float64:
		if !Finite(v) {
			return nil // JSON.stringify
		}
		return Number(FormatNumber(v))
	}
	return v
}

// AsObject returns v as an object, or nil. All read methods work on a nil *Object (everything is missing).
func AsObject(v any) *Object {
	o, _ := v.(*Object)
	return o
}

func (o *Object) index(key string) int {
	if o != nil {
		for i := range o.members {
			if o.members[i].key == key {
				return i
			}
		}
	}
	return -1
}

func (o *Object) Get(key string) any {
	if i := o.index(key); i >= 0 {
		return o.members[i].val
	}
	return Undefined
}

func (o *Object) Has(key string) bool { return o.index(key) >= 0 }

// Set replaces the value in place, or appends the key.
func (o *Object) Set(key string, val any) {
	val = normalize(val)
	if i := o.index(key); i >= 0 {
		o.members[i].val = val
		return
	}
	o.members = append(o.members, member{key, val})
}

// Update sets a string attribute and reports whether its text changed.
func (o *Object) Update(key, val string) bool {
	if o.Str(key) == val {
		return false
	}
	o.Set(key, val)
	return true
}

func (o *Object) Delete(key string) bool {
	i := o.index(key)
	if i < 0 {
		return false
	}
	o.members = append(o.members[:i], o.members[i+1:]...)
	return true
}

func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	keys := make([]string, len(o.members))
	for i, m := range o.members {
		keys[i] = m.key
	}
	return keys
}

// Str is String(o[key] ?? "").
func (o *Object) Str(key string) string { return o.StrOr(key, "") }

// StrOr is String(o[key] ?? def).
func (o *Object) StrOr(key, def string) string {
	if v := o.Get(key); !Nullish(v) {
		return String(v)
	}
	return def
}

// Num is Number(o[key] ?? def).
func (o *Object) Num(key string, def float64) float64 {
	if v := o.Get(key); !Nullish(v) {
		return ToNumber(v)
	}
	return def
}

// Array returns the array under key, or nil.
func (o *Object) Array(key string) *Array {
	a, _ := o.Get(key).(*Array)
	return a
}

// Children returns the array under key and creates it when it is missing.
func (o *Object) Children(key string) *Array {
	if a := o.Array(key); a != nil {
		return a
	}
	a := &Array{}
	o.Set(key, a)
	return a
}

// List is the items of a possibly nil array.
func (a *Array) List() []any {
	if a == nil {
		return nil
	}
	return a.Items
}

func (a *Array) Push(v any) { a.Items = append(a.Items, normalize(v)) }

func (a *Array) PushFront(v any) { a.Items = append([]any{normalize(v)}, a.Items...) }

func (a *Array) Remove(i int) { a.Items = append(a.Items[:i], a.Items[i+1:]...) }

// Clone is a deep copy.
func Clone(v any) any {
	switch v := v.(type) {
	case *Object:
		return v.Clone()
	case *Array:
		c := &Array{Items: make([]any, len(v.Items))}
		for i, item := range v.Items {
			c.Items[i] = Clone(item)
		}
		return c
	}
	return v
}

func (o *Object) Clone() *Object {
	if o == nil {
		return nil
	}
	c := &Object{members: make([]member, len(o.members), len(o.members)+2)}
	for i, m := range o.members {
		c.members[i] = member{m.key, Clone(m.val)}
	}
	return c
}

// MapStrings is a deep copy with every string value (not the keys) passed through f.
func MapStrings(v any, f func(string) string) any {
	switch v := v.(type) {
	case string:
		return f(v)
	case *Object:
		c := &Object{members: make([]member, len(v.members))}
		for i, m := range v.members {
			c.members[i] = member{m.key, MapStrings(m.val, f)}
		}
		return c
	case *Array:
		c := &Array{Items: make([]any, len(v.Items))}
		for i, item := range v.Items {
			c.Items[i] = MapStrings(item, f)
		}
		return c
	}
	return v
}
