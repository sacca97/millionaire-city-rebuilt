package game

import (
	"math"
	"slices"
	"strconv"

	"mcity/jsn"
	"mcity/rules"
	"mcity/save"
	"mcity/store"
)

type investRules struct{ timeMs, target, inversion, rewardCoins, rewardCash float64 }

func loadInvest(r *rules.Rules) investRules {
	var def rules.Attrs
	for _, d := range r.Definitions("investDefinitions.xml") {
		if d["showInABTest"] == "" {
			def = d
			break
		}
	}
	return investRules{
		timeMs: jsn.OrElse(def.Num("time"), 20) * 86_400_000, target: jsn.OrElse(def.Num("target"), 4_000_000),
		inversion: jsn.OrZero(def.Num("inversion")), rewardCoins: jsn.OrZero(def.Num("rewardDCCoins")), rewardCash: jsn.OrZero(def.Num("rewardDCCash")),
	}
}

// Offline friends are rich enough to always reach the target.
const friendCompanyValue = 100_000_000.0

func isInvestmentOf(extID string) func(any) bool {
	return func(v any) bool { return save.Is(v, "investment") && jsn.AsObject(v).Str("extId") == extID }
}

func findInvestment(doc *jsn.Object, extID string) *jsn.Object {
	list := doc.Children("investmentsList")
	if i := slices.IndexFunc(list.Items, isInvestmentOf(extID)); i >= 0 {
		return jsn.AsObject(list.Items[i])
	}
	return nil
}

func (s *Service) addInvestment(doc *jsn.Object, extID, id string) {
	doc.Children("investmentsList").Push(save.Element("investment", nil,
		"extId", extID, "userId", "-1", "value", "0", "time", num(s.invest.timeMs), "remindTime", "0", "state", "2",
		"startedAt", id, "id", id))
}

// refreshInvestments finishes (state 2 -> 3) the investments whose time has elapsed.
func (s *Service) refreshInvestments(doc *jsn.Object, now int64) (changed bool) {
	for _, v := range doc.Children("investmentsList").Items {
		if !save.Is(v, "investment") {
			continue
		}
		e := jsn.AsObject(v)
		switch e.Num("state", 1) {
		case 2:
			started := float64(now)
			if present(e, "startedAt") {
				started = jsn.OrElse(jsn.ToNumber(e.Get("startedAt")), started)
			}
			left := s.invest.timeMs - (float64(now) - started)
			value := e.Num("value", 0)
			if left > 0 && value < s.invest.target {
				e.Set("time", num(math.Trunc(left)))
				continue
			}
			e.Set("state", "3")
			e.Set("time", "0")
			e.Set("value", num(math.Max(value, friendCompanyValue)))
			changed = true
		case 3:
			if e.Get("time") != "0" {
				e.Set("time", "0")
				changed = true
			}
		}
	}
	return changed
}

func (s *Service) investments(user int64) *jsn.Object {
	doc := s.get(user, store.Investments)
	if s.refreshInvestments(doc, s.now()) {
		s.put(user, store.Investments, doc)
	}
	return doc
}

// investmentsList answers the investments that are not dismissed (state < 11).
func (s *Service) investmentsList(user int64, _ string, _ any) []reply {
	doc := s.investments(user)
	started, rewarded := doc.StrOr("investmentsStarted", "0"), doc.StrOr("investmentsRewarded", "0")
	visible := jsn.Arr()
	for _, v := range doc.Children("investmentsList").Items {
		if jsn.AsObject(v).Num("state", 1) < 11 {
			visible.Push(v)
		}
	}
	doc.Set("investmentsStarted", started)
	doc.Set("investmentsRewarded", rewarded)
	doc.Set("investmentsList", visible)
	return one(save.ForClient(doc))
}

// noop answers the commands that need other players or the web platform.
func (s *Service) noop(user int64, name string, dat any) []reply {
	var out *jsn.Object
	switch name {
	case "ask_for_help", "ask_for_cash":
		out = jsn.Obj("help_id", "null", "time_passed", "0", "time_total", "0")
	case "postReward":
		out = jsn.Obj("postCount", 0)
	default:
		out = s.investCommand(user, name, jsn.AsObject(dat))
	}
	s.bumpSync(user)
	return one(out)
}

func (s *Service) investCommand(user int64, name string, payload *jsn.Object) *jsn.Object {
	doc := s.investments(user)
	extID := payload.StrOr("fExtId", "")
	now := strconv.FormatInt(s.now(), 10)
	switch name {
	case "invest_on_friend":
		coins := save.Profile(s.get(user, store.Universe)).Num("DCCoins", 0)
		if extID == "" || findInvestment(doc, extID) != nil || coins < s.invest.inversion {
			return jsn.Obj("id", "null")
		}
		s.addInvestment(doc, extID, now)
		s.put(user, store.Investments, doc)
		return jsn.Obj("id", now)
	case "invest_on_friend_reminder":
		e := findInvestment(doc, extID)
		if e == nil {
			return jsn.Obj("id", "null")
		}
		e.Set("updatedAt", now)
		s.put(user, store.Investments, doc)
		return jsn.Obj("id", e.StrOr("id", "0"))
	case "invest_cancel":
		list := doc.Children("investmentsList")
		i := slices.IndexFunc(list.Items, isInvestmentOf(extID))
		if i < 0 || !(jsn.AsObject(list.Items[i]).Num("state", 1) < 3) {
			return status("false")
		}
		list.Remove(i)
		s.put(user, store.Investments, doc)
		return status("true")
	case "invest_results":
		e := findInvestment(doc, extID)
		if e == nil || e.Num("state", 0) != 3 {
			return status("false")
		}
		state, success := "11", "false"
		if e.Num("value", 0) >= s.invest.target {
			state, success = "10", "true"
			doc.Set("investmentsRewarded", num(doc.Num("investmentsRewarded", 0)+1))
		}
		e.Set("state", state)
		s.put(user, store.Investments, doc)
		return status(success)
	}
	return status("false") // invest_get_inversion
}

// InvestInNPCs is "Send Investment Request" answered by the offline friends: each NPC without a running investment
// accepts at once. A claimed one (state 10 or 11) is replaced, or three NPCs would cap the 10-investment missions.
func (s *Service) InvestInNPCs(user int64) (out *jsn.Object, err error) {
	defer catch(&err)
	doc := s.get(user, store.Investments)
	now := s.now()
	s.refreshInvestments(doc, now)
	created := jsn.Arr()
	for i, npc := range NPCFriendIDs {
		if e := findInvestment(doc, npc); e != nil {
			if !(jsn.ToNumber(e.Get("state")) >= 10) {
				continue
			}
			list := doc.Array("investmentsList")
			list.Items = slices.DeleteFunc(list.Items, isInvestmentOf(npc))
		}
		s.addInvestment(doc, npc, strconv.FormatInt(now+int64(i), 10))
		created.Push(npc)
	}
	if n := len(created.Items); n > 0 {
		started := jsn.ToNumber(doc.Get("investmentsStarted"))
		if !(started > 0) {
			started = 0
		}
		doc.Set("investmentsStarted", num(started+float64(n)))
	}
	s.put(user, store.Investments, doc)
	return jsn.Obj("ok", true, "created", len(created.Items), "extIds", created), nil
}
