package game

import (
	"maps"
	"math"
	"slices"
	"strings"

	"mcity/jsn"
	"mcity/save"
	"mcity/store"
)

type itemAmount struct {
	sku    string
	amount float64
}

type missionReward struct {
	coins, cash, exp float64
	items            []itemAmount
}

// missionReward reads rewardType / rewardAmount ("coins;exp" or item skus); group 1 and 2 are the A/B test variants.
func (s *Service) missionReward(sku string, group float64) (out missionReward, ok bool) {
	def, ok := s.missions[sku]
	if !ok {
		return out, false
	}
	pick := func(key string) string {
		if group == 1 || group == 2 {
			if v := def[key+"ABtest"+num(group)]; v != "" {
				return v
			}
		}
		return def[key]
	}
	amounts := strings.Split(pick("rewardAmount"), ";")
	i := 0
	for _, kind := range strings.Split(pick("rewardType"), ";") {
		if kind == "" {
			continue
		}
		n := 0.0
		if i < len(amounts) {
			n = jsn.OrZero(math.Trunc(jsn.ParseNumber(amounts[i])))
		}
		i++
		switch kind {
		case "coins":
			out.coins += n
		case "cash":
			out.cash += n
		case "exp":
			out.exp += n
		default:
			out.items = append(out.items, itemAmount{kind, n})
		}
	}
	return out, true
}

// stepMission advances a mission by one step (up -> reached -> given) and reports whether it is rewarded now.
func stepMission(up, reached, given save.Set, sku string) bool {
	switch {
	case given[sku]:
	case reached[sku]:
		delete(reached, sku)
		given[sku] = true
		return true
	case up[sku]:
		delete(up, sku)
		reached[sku] = true
	default:
		up[sku] = true
	}
	return false
}

func (s *Service) updateMissions(user int64, payload *jsn.Object) []reply {
	universe := s.get(user, store.Universe)
	profile := save.Profile(universe)
	if profile == nil {
		return nil
	}
	if incoming := incomingElement(payload.Get("xml"), "Missions"); incoming != nil {
		save.ReplaceChild(profile.Children("Profile"), "Missions", incoming)
		s.put(user, store.Universe, universe)
		return nil
	}
	sku := payload.StrOr("sku", "")
	if sku == "" {
		return nil
	}
	group := 0.0
	for _, flag := range strings.Split(profile.Str("flags"), ",") {
		if v, ok := strings.CutPrefix(flag, "missionAltReward:"); ok {
			v, _, _ = strings.Cut(v, ":")
			group = jsn.ParseNumber(v)
			break
		}
	}
	missions := save.ChildOrNew(profile.Children("Profile"), "Missions").Children("Missions")
	up, reached, given := save.ChunkSet(missions, "Up"), save.ChunkSet(missions, "Reached"), save.ChunkSet(missions, "Given")
	var reward missionReward
	known := false
	if reached[sku] && !given[sku] {
		reward, known = s.missionReward(sku, group)
	}
	rewarded := stepMission(up, reached, given, sku)
	save.SetChunk(missions, "Up", up.String())
	save.SetChunk(missions, "Reached", reached.String())
	save.SetChunk(missions, "Given", given.String())

	if rewarded && known {
		security := jsn.AsObject(payload.Get("security"))
		for _, v := range []struct {
			key, now string
			gain     float64
		}{{"exp", "expNow", reward.exp}, {"DCCoins", "coinsNow", reward.coins}, {"DCCash", "cashNow", reward.cash}} {
			value := jsn.OrZero(profile.Num(v.key, 0)) + v.gain
			if now := jsn.ToNumber(security.Get(v.now)); jsn.Finite(now) {
				value = math.Max(now, value)
			}
			profile.Set(v.key, num(value))
		}
		if len(reward.items) > 0 {
			storage := s.get(user, store.Storage)
			for _, item := range reward.items {
				adjustStorage(storage, item.sku, jsn.OrElse(item.amount, 1))
			}
			s.put(user, store.Storage, storage)
		}
	}
	s.put(user, store.Universe, universe)
	return nil
}

// upsertCounts writes the "sku/count" chunk of a <tag> child.
func upsertCounts(list *jsn.Array, tag string, counts save.Counts) {
	var parts []string
	for _, sku := range slices.SortedFunc(maps.Keys(counts), localeCompare) {
		parts = append(parts, sku+"/"+num(counts[sku]))
	}
	save.SetChunk(list, tag, strings.Join(parts, ","))
}

func (s *Service) updatePollManager(user int64, payload *jsn.Object) []reply {
	universe := s.get(user, store.Universe)
	profile := save.Profile(universe)
	if profile == nil {
		return nil
	}
	if incoming := incomingElement(payload.Get("xml"), "PollManager"); incoming != nil {
		save.ReplaceChild(profile.Children("Profile"), "PollManager", incoming)
	} else {
		kind := payload.StrOr("type", "")
		if kind == "" {
			return nil
		}
		sku := kind + payload.StrOr("parameter", "")
		poll := save.ChildOrNew(profile.Children("Profile"), "PollManager").Children("PollManager")
		counts := save.ParseCounts(save.Child(poll, "Count").Str("chunk"))
		if strings.ToLower(payload.StrOr("action", "")) == "add" {
			counts[sku]++
		} else {
			value := payload.Num("value", 0)
			if !jsn.Finite(value) {
				return nil
			}
			counts[sku] = value
		}
		upsertCounts(poll, "Count", counts)
	}
	save.NormalizeCompletedTutorial(s.rules, universe, s.now())
	s.put(user, store.Universe, universe)
	return nil
}
