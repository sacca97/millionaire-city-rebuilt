package save

import (
	"math"

	"mcity/jsn"
	"mcity/rules"
)

// House states have id 1 and a mode: 1 waiting for a contract, 4 renting, 5 rent ready, 6 giving rent, 7 abandoned,
// 14 and 15 short client-side transitions. time is what is left of the mode in ms, counted from savedAt.

// NormalizeRent brings the timer of a house up to date and repairs inconsistent states. It reports whether anything changed.
func NormalizeRent(r *rules.Rules, itemChildren *jsn.Array, now int64) bool {
	state := Child(itemChildren, "State")
	if state == nil {
		itemChildren.PushFront(Element("State", nil, "id", "1", "mode", "1", "time", "0"))
		return true
	}
	changed := state.Update("id", "1")
	set := func(key, val string) { changed = state.Update(key, val) || changed }

	mode, contract := state.Str("mode"), jsn.Trim(state.Str("contractSku"))
	if mode == "6" {
		return changed // the client saved it while handing over the rent and finishes it itself
	}
	if waiting := mode == "1" || (contract != "" && (mode == "14" || mode == "15")); waiting || contract == "" {
		set("mode", "1")
		set("time", "0")
		stale := []string{"accelerated"} // the rest goes on the next load; update_item compares states to detect repeats
		if waiting {
			stale = []string{"contractSku", "contractGroupSku", "savedAt", "accelerated", "doubleRent"}
		}
		for _, key := range stale {
			changed = state.Delete(key) || changed
		}
		return changed
	}
	if mode != "5" && mode != "7" {
		mode = "4"
		set("mode", mode)
	}
	if state.Str("time") == "" {
		set("time", "0")
	}

	left, savedAt := jsn.OrZero(state.Num("time", 0)), jsn.OrZero(state.Num("savedAt", 0))
	abandonAfter := abandonMs(r, contract, left)
	nowText := jsn.FormatNumber(float64(now))
	run := func(mode string, left float64) {
		set("mode", mode)
		set("time", jsn.FormatNumber(left))
		set("savedAt", nowText)
	}
	abandon := func() {
		set("mode", "7")
		set("time", "0")
	}
	switch {
	case mode == "7":
		set("time", "0")
	case left <= 0:
		if mode == "5" {
			run("5", abandonAfter)
		}
	case savedAt <= 0:
		set("savedAt", nowText)
	default:
		left -= math.Max(0, float64(now)-savedAt)
		if mode == "4" && left <= 0 { // the rent became ready while nobody was playing
			mode = "5"
			left += abandonAfter
		}
		if left > 0 {
			run(mode, left)
		} else {
			abandon()
		}
	}
	return changed
}

// abandonMs is how long rent stays ready before the tenants leave.
func abandonMs(r *rules.Rules, contract string, fallback float64) float64 {
	income := r.ContractMs(contract)
	if income == 0 {
		income = math.Max(0, fallback)
	}
	return math.Max(math.Round(income*r.AbandonPercent/100), r.AbandonMinMs)
}

// NormalizeConstruction brings the timer of a building site (state id 0) up to date.
func NormalizeConstruction(state *jsn.Object, now int64) bool {
	left, savedAt := jsn.OrZero(state.Num("time", 0)), jsn.OrZero(state.Num("savedAt", 0))
	if left <= 0 {
		return state.Update("time", "0")
	}
	changed := false
	if savedAt > 0 {
		if elapsed := float64(now) - savedAt; elapsed > 0 {
			changed = state.Update("time", jsn.FormatNumber(math.Max(0, left-elapsed)))
		}
	}
	return state.Update("savedAt", jsn.FormatNumber(float64(now))) || changed
}
