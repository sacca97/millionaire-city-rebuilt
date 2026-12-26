package game

import (
	"testing"

	"mcity/jsn"
	"mcity/store"
)

func batch(t *testing.T, s *Service, fn func()) {
	t.Helper()
	if err := s.store.Batch(func() error {
		if _, err := s.store.EnsureUser(); err != nil {
			return err
		}
		fn()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Every command of the table must answer a default save and an empty payload without an offlineError.
func TestEveryCommandAnswers(t *testing.T) {
	s := newTestService(t)
	batch(t, s, func() {
		for name := range commands {
			out := s.Handle(store.DefaultUserID, jsn.Obj("_cmd", name, "_dat", jsn.Obj()))
			if len(out) == 0 {
				t.Errorf("%s: no response", name)
				continue
			}
			p := jsn.AsObject(out[0].(*jsn.Object))
			if p.Str("_cmd") != name || jsn.AsObject(p.Get("_dat")).Has("offlineError") || !p.Has("_sync") {
				t.Errorf("%s: %s", name, jsn.Text(p))
			}
		}
	})
}

func TestMissingPayload(t *testing.T) {
	s := newTestService(t)
	batch(t, s, func() {
		for name, offline := range map[string]bool{"update_item": true, "update_collectible": true, "update_money": false} {
			p := s.Handle(store.DefaultUserID, jsn.Obj("_cmd", name))[0].(*jsn.Object)
			if got := jsn.AsObject(p.Get("_dat")).Has("offlineError"); got != offline {
				t.Errorf("%s: %s", name, jsn.Text(p))
			}
		}
	})
}

func npcPlayer(tutorialEnd string, houses ...[3]string) *jsn.Object {
	items := jsn.Arr()
	for _, h := range houses {
		items.Push(jsn.Obj("Item", jsn.Arr(jsn.Obj("State", jsn.Arr(), "id", h[2], "mode", "4")), "sid", h[0], "csid", "1", "sku", h[1]))
	}
	return jsn.Obj("universe", jsn.Arr(
		jsn.Obj("Profile", jsn.Arr(), "tutorialEnd", tutorialEnd),
		jsn.Obj("World", jsn.Arr(jsn.Obj("Company", items, "whose", "0", "sid", "1")))))
}

func TestNPCUpgradesInOrderUpToTheCap(t *testing.T) {
	p := npcPlayer("1", [3]string{"1", "houses_001_001", "1"}, [3]string{"2", "houses_001_001", "1"},
		[3]string{"3", "houses_001_001", "1"}, [3]string{"4", "HeadQuarter", "1"})
	doc := jsn.Obj()
	if !grantNPCUpgrades(p, doc, "2026-11-01", 2) {
		t.Fatal("nothing granted")
	}
	got := upgradeRecords(doc)
	want := []upgrade{
		{"1", "1", NPCFriendIDs[0], "0", "2026-11-01"},
		{"1", "2", NPCFriendIDs[0], "0", "2026-11-01"},
		{"1", "3", NPCFriendIDs[1], "0", "2026-11-01"},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatal(got)
	}
	if grantNPCUpgrades(p, doc, "2026-11-01", 2) {
		t.Fatal("not idempotent")
	}
}

func TestCollectedHouseWaitsForTheNextDay(t *testing.T) {
	p := npcPlayer("1", [3]string{"1", "houses_001_001", "1"})
	doc := jsn.Obj()
	grantNPCUpgrades(p, doc, "2026-11-01", 5)
	setUpgradeRecords(doc, nil) // rent collected with upgradeType
	if grantNPCUpgrades(p, doc, "2026-11-01", 5) || len(upgradeRecords(doc)) != 0 {
		t.Fatal("upgraded again the same day")
	}
	if !grantNPCUpgrades(p, doc, "2026-11-02", 5) || len(upgradeRecords(doc)) != 1 {
		t.Fatal("not upgraded the next day")
	}
}

func TestNoNPCUpgradesBeforeTutorialOrOffRent(t *testing.T) {
	for _, p := range []*jsn.Object{
		npcPlayer("0", [3]string{"1", "houses_001_001", "1"}),
		npcPlayer("1", [3]string{"1", "houses_001_001", "5"}),
	} {
		if grantNPCUpgrades(p, jsn.Obj(), "d", 5) {
			t.Fatal(jsn.Text(p))
		}
	}
}

func TestInvestInNPCs(t *testing.T) {
	s := newTestService(t)
	s.now = func() int64 { return 1_000_000 }
	batch(t, s, func() {
		invest := func() string {
			out, err := s.InvestInNPCs(store.DefaultUserID)
			if err != nil {
				t.Fatal(err)
			}
			return jsn.Text(out.Get("extIds"))
		}
		all := jsn.Text(strs(NPCFriendIDs[:]))
		if got := invest(); got != all {
			t.Fatal(got)
		}
		if got := invest(); got != "[]" {
			t.Fatal("not idempotent", got)
		}
		doc := s.get(store.DefaultUserID, store.Investments)
		findInvestment(doc, NPCFriendIDs[0]).Set("state", "10")
		s.put(store.DefaultUserID, store.Investments, doc)
		if got := invest(); got != jsn.Text(strs(NPCFriendIDs[:1])) {
			t.Fatal(got)
		}
		doc = s.get(store.DefaultUserID, store.Investments)
		if n := len(doc.Array("investmentsList").Items); n != 3 || doc.Str("investmentsStarted") != "4" {
			t.Fatal(jsn.Text(doc))
		}
	})
}
