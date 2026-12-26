package save

import (
	"testing"

	"mcity/jsn"
	"mcity/rules"
)

var testRules = rules.Load(rules.DataDir("../../.."))

func TestNormalizeRent(t *testing.T) {
	const now = 100_000_000_000
	hour := int64(3_600_000)
	contract := ""
	for sku := range testRules.ContractHours {
		if testRules.ContractMs(sku) == float64(hour) {
			contract = sku
		}
	}
	if contract == "" {
		t.Fatal("no one-hour contract")
	}
	state := func(mode string, left, saved int64) *jsn.Object {
		return Element("State", nil, "id", "1", "mode", mode, "time", jsn.String(jsn.Obj("n", left).Get("n")), "savedAt", jsn.String(jsn.Obj("n", saved).Get("n")), "contractSku", contract)
	}
	for _, c := range []struct {
		name       string
		in         *jsn.Object
		mode, time string
	}{
		{"running", state("4", hour, now-1000), "4", "3599000"},
		{"ready while away", state("4", hour, now-hour-1000), "5", "3599000"},
		{"abandoned while away", state("4", hour, now-2*hour), "7", "0"},
		{"ready", state("5", hour, now-1000), "5", "3599000"},
		{"ready without a time", state("5", 0, 0), "5", "3600000"},
		{"ready too long", state("5", hour, now-hour), "7", "0"},
		{"giving rent is left alone", state("6", 5, 1), "6", "5"},
		{"transition", state("14", 5, 1), "1", "0"},
		{"clock went back", state("4", hour, now+5000), "4", "3600000"},
		{"no contract", Element("State", nil, "id", "1", "mode", "4", "time", "9"), "1", "0"},
	} {
		children := jsn.Arr(c.in)
		NormalizeRent(testRules, children, now)
		if got := Child(children, "State"); got.Str("mode") != c.mode || got.Str("time") != c.time {
			t.Errorf("%s: %s", c.name, jsn.Text(got))
		}
		if NormalizeRent(testRules, children, now) {
			t.Errorf("%s: second run changed %s", c.name, jsn.Text(children))
		}
	}
}

func TestNames(t *testing.T) {
	if got := DecodeCodes(EncodeCodes("Città 🏙")); got != "Città 🏙" {
		t.Error(got)
	}
	if got := DecodeCodes("65,55356,66"); got != "AB" { // half a pair, written by older servers
		t.Error(got)
	}
}

func TestLostTutorialBuildingsComeBack(t *testing.T) {
	universe := FreshSave("1")[0].Doc
	Profile(universe).Set("tutorialEnd", "1")
	if !NormalizeCompletedTutorial(testRules, universe, 1) {
		t.Fatal("no repair")
	}
	items := Company(universe, "whose", "0").Array("Company")
	for _, sku := range []string{"HeadQuarter", tutorialHouse, tutorialTree} {
		if findItem(items, func(i *jsn.Object) bool { return i.Str("sku") == sku }) < 0 {
			t.Error("missing", sku)
		}
	}
	if NormalizeCompletedTutorial(testRules, universe, 1) {
		t.Error("not stable")
	}
}
