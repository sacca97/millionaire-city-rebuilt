package jsn

import (
	"math"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	for _, text := range []string{
		`{"b":1,"a":[1,-2,3.5,1e21,0.1,18446744073709551615,1.0,null,true,"é\u0001\"\\&"],"":{}}`,
		`"\b\f\n\r\t\u001f"`, `[]`, `-0`,
	} {
		v, err := Parse(text)
		if err != nil || Text(v) != text {
			t.Errorf("%s -> %s, %v", text, Text(v), err)
		}
	}
	v, err := Parse(` { "a" : 1 , "b" : 2, "a" : "\ud83d\ude00\ud83d" } `)
	if err != nil || Text(v) != "{\"a\":\"\U0001F600\uFFFD\",\"b\":2}" {
		t.Errorf("%s %v", Text(v), err)
	}
	for _, bad := range []string{"", "{", "[1,]", "{a:1}", "01", "1.", "tru", `"\x"`, "\"\n\"", "1 2", `"\`, `"\u12`, strings.Repeat("[", 100000)} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%.20q must not parse", bad)
		}
	}
}

func TestJSNumbers(t *testing.T) {
	for in, want := range map[string]float64{"": 0, " 12 ": 12, "1e3": 1000, "0x1F": 31, "+5": 5, ".5": 0.5, "5.": 5, "-Infinity": math.Inf(-1), "1e999": math.Inf(1)} {
		if got := ParseNumber(in); got != want {
			t.Errorf("Number(%q) = %v", in, got)
		}
	}
	for _, in := range []string{"x", "inf", "nan", "1_0", "0x", "1a", "e", "--1", "1 2"} {
		if got := ParseNumber(in); !math.IsNaN(got) {
			t.Errorf("Number(%q) = %v", in, got)
		}
	}
	for want, in := range map[string]float64{"1e+21": 1e21, "1e-7": 1e-7, "0.000001": 1e-6, "100000000000000000000": 1e20, "1.5": 1.5, "0": math.Copysign(0, -1), "-3": -3} {
		if got := FormatNumber(in); got != want {
			t.Errorf("String(%v) = %q, want %q", in, got, want)
		}
	}
}
