package game

import (
	"math"
	"strings"

	"mcity/jsn"
	"mcity/save"
	"mcity/store"
)

// welcomeProgress reports both NPC timers: the time left until the next daily bonus.
func (s *Service) welcomeProgress(user int64, _ string, _ any) []reply {
	at := jsn.OrZero(jsn.ParseNumber(s.meta(userKey("daily_bonus_at_", user))))
	left := num(math.Trunc(math.Max(at-float64(s.now()), 0)))
	doc := s.get(user, store.Welcome)
	doc.Set("npcRonaldTimeLeft", left)
	doc.Set("npcCindyTimeLeft", left)
	return one(save.ForClient(doc))
}

func (s *Service) getWorld(user int64, _ string, dat any) []reply {
	return one(save.UniverseForClient(s.world(user, jsn.AsObject(dat))))
}

func (s *Service) world(user int64, payload *jsn.Object) *jsn.Object {
	universe := s.get(user, store.Universe)
	collectibles := s.collectiblesDoc(user)
	target := payload.Num("targetUserId", float64(store.DefaultUserID))
	if jsn.Finite(target) && target != float64(store.DefaultUserID) {
		// Another city is a read-only visit.
		if city := save.NeighborCity(target, save.Profile(universe).Num("bossGenre", 0)); city != nil {
			return city
		}
		if target == math.Trunc(target) && math.Abs(target) < 9e15 {
			saved, err := s.store.OptionalDocument(int64(target), store.Universe)
			check(err)
			if saved != nil {
				return saved
			}
		}
		// Unknown id: never hand back the player's own world (the client would treat it as a visit).
		return save.VisitorCity(target)
	}

	profile := save.Profile(universe)
	now := float64(s.now())
	expired := false
	for _, key := range profile.Keys() {
		if strings.HasSuffix(key, "TimeOver") && jsn.ToNumber(profile.Get(key))-now < 0 {
			expired = profile.Delete(key)
		}
	}
	if expired {
		s.put(user, store.Universe, universe)
	}
	// The NPC friends upgrade some houses; the get_upgrades_list of the same boot cmdList reports them.
	upgrades := s.get(user, store.Upgrades)
	if grantNPCUpgrades(universe, upgrades, s.dayKey(0), s.upgradesPerDay) {
		s.put(user, store.Upgrades, upgrades)
	}
	if s.collectiblesUnlocked(profile) {
		projectPendingCollectibles(universe, collectibles)
	}
	// <sku>TimeLeft is shown to the client, not stored.
	projectServiceTimes(profile, s.now())
	return universe
}
