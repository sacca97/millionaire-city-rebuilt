package save

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"mcity/jsn"
)

var (
	escaper   = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;", "'", "&apos;")
	unescaper = strings.NewReplacer("&quot;", `"`, "&apos;", "'", "&lt;", "<", "&gt;", ">", "&amp;", "&")
)

// ForClient is a copy the client can turn into XML: control characters removed, attribute values escaped.
func ForClient(doc *jsn.Object) *jsn.Object {
	return jsn.MapStrings(doc, func(s string) string { return escaper.Replace(CleanText(s)) }).(*jsn.Object)
}

// UniverseForClient is ForClient for a city. Its names may already be escaped in old saves, and cityNameCodes wins over cityname.
func UniverseForClient(doc *jsn.Object) *jsn.Object {
	out := ForClient(doc)
	stored, profile := Profile(doc), Profile(out)
	if stored == nil {
		return out
	}
	clean := func(s string) string { return CleanText(unescaper.Replace(s)) }
	name := clean(DecodeCodes(stored.Str("cityNameCodes")))
	if name == "" {
		name = clean(stored.Str("cityname"))
	}
	if name != "" || stored.Has("cityname") {
		profile.Set("cityname", escaper.Replace(name))
		profile.Set("cityNameCodes", EncodeCodes(name))
	}
	if stored.Has("userName") {
		profile.Set("userName", escaper.Replace(clean(stored.Str("userName"))))
	}
	return out
}

// CleanText removes the control characters that XML 1.0 forbids, and DEL.
func CleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 0x7F || (r < 0x20 && r != '\t' && r != '\n' && r != '\r') {
			return -1
		}
		return r
	}, s)
}

// EncodeCodes writes a name as comma separated UTF-16 units, the format of cityNameCodes.
func EncodeCodes(name string) string {
	var codes []string
	for _, unit := range utf16.Encode([]rune(name)) {
		codes = append(codes, strconv.Itoa(int(unit)))
	}
	return strings.Join(codes, ",")
}

func DecodeCodes(codes string) string {
	var units []uint16
	for _, part := range strings.Split(codes, ",") {
		if n, err := strconv.ParseUint(strings.TrimSpace(part), 10, 16); err == nil && n > 0 {
			units = append(units, uint16(n))
		}
	}
	// Older servers stored only the first half of a surrogate pair; such a half is dropped.
	return strings.ReplaceAll(string(utf16.Decode(units)), string(utf8.RuneError), "")
}
