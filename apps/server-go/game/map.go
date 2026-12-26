package game

import (
	"math"
	"strings"

	"mcity/jsn"
	"mcity/save"
	"mcity/store"
)

func (s *Service) updateMap(user int64, payload *jsn.Object) []reply {
	universe := s.get(user, store.Universe)
	tag := map[string]string{"terrain": "Terrain", "road": "Road"}[strings.ToLower(payload.Str("type"))]
	entry := save.Map(universe)
	if entry == nil || tag == "" || !present(payload, "x") || !present(payload, "y") {
		return nil
	}
	tile := payload.Str("x") + ":" + payload.Str("y")
	action := strings.ToLower(payload.Str("action"))
	sets := map[string]save.Set{"Terrain": save.ChunkSet(entry.Array("Map"), "Terrain"), "Road": save.ChunkSet(entry.Array("Map"), "Road")}
	had := sets[tag][tile]
	has := !strings.Contains(action, "del") && !strings.Contains(action, "remove")
	if has {
		sets[tag][tile] = true
	} else {
		delete(sets[tag], tile)
	}
	next := jsn.Arr()
	for _, t := range []string{"Terrain", "Road"} {
		if len(sets[t]) > 0 {
			next.Push(save.Element(t, nil, "chunk", sets[t].String()))
		}
	}
	entry.Set("Map", next)
	if had != has {
		applySecurityFallback(save.Profile(universe), jsn.AsObject(payload.Get("security")))
	}
	s.put(user, store.Universe, universe)
	return nil
}

var plotUnlockOrder = [25]int{4, 3, 3, 3, 4, 3, 2, 1, 2, 3, 3, 1, 0, 1, 3, 3, 2, 1, 2, 3, 4, 3, 3, 3, 4}

// plotStates parses the plot states (2 owned, 1 unlocked, 0 locked); empty text gives the initial city.
func plotStates(text string) []float64 {
	if text == "" {
		states := make([]float64, len(plotUnlockOrder))
		for i, tier := range plotUnlockOrder {
			states[i] = float64(max(2-tier, 0))
		}
		return states
	}
	var states []float64
	for _, part := range strings.Split(text, ",") {
		states = append(states, jsn.ParseNumber(part))
	}
	return states
}

// unlockNextPlots unlocks the next tier once every plot of the bought tier is owned.
func unlockNextPlots(states []float64, bought float64) {
	if bought != math.Trunc(bought) || bought < 0 || bought >= float64(len(plotUnlockOrder)) {
		return
	}
	tier := plotUnlockOrder[int(bought)]
	for i, t := range plotUnlockOrder {
		if t == tier && (i >= len(states) || states[i] != 2) {
			return
		}
	}
	for i, t := range plotUnlockOrder {
		if t == tier+1 && i < len(states) && states[i] == 0 {
			states[i] = 1
		}
	}
}

func joinStates(states []float64) string {
	parts := make([]string, len(states))
	for i, v := range states {
		parts[i] = num(v)
	}
	return strings.Join(parts, ",")
}

func (s *Service) updatePlots(user int64, payload *jsn.Object) []reply {
	universe := s.get(user, store.Universe)
	plots := save.Child(save.Profile(universe).Array("Profile"), "Plots")
	if plots == nil {
		return nil
	}
	states := plotStates(plots.Str("type"))
	before := joinStates(states)
	index := payload.Num("index", -1)
	if !jsn.Finite(index) || index != math.Trunc(index) || index < 0 || index >= float64(len(states)) {
		return nil
	}
	if strings.ToLower(payload.Str("action")) == "bought" {
		states[int(index)] = 2
		unlockNextPlots(states, index)
	}
	after := joinStates(states)
	plots.Set("type", after)
	if before != after {
		applySecurityFallback(save.Profile(universe), jsn.AsObject(payload.Get("security")))
	}
	s.put(user, store.Universe, universe)
	return nil
}

// updateNextRent stores -1 and 0 as they are, and a delay of up to 3 days as an absolute time.
func (s *Service) updateNextRent(user int64, payload *jsn.Object) []reply {
	seconds := jsn.ToNumber(payload.Get("next_rent"))
	if !jsn.Finite(seconds) || seconds < -1 || seconds > 259200 {
		return nil
	}
	if seconds != 0 && seconds != -1 {
		seconds = float64(s.now()) + seconds*1000
	}
	s.setMeta(userKey("next_rent_", user), num(seconds))
	return nil
}
