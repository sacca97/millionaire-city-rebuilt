// Package game answers the /Game commands on the stored save documents.
package game

import (
	"errors"
	"log"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mcity/jsn"
	"mcity/rules"
	"mcity/save"
	"mcity/store"
)

type Options struct{ UpgradesPerDay int }

// Service handles commands. Calls are serialised by the store lock (every method runs inside store.Batch).
type Service struct {
	store          *store.Store
	rules          *rules.Rules
	upgradesPerDay int
	now            func() int64 // milliseconds
	random         func() float64
	doubleRent     map[int64]bool // pending "double rent" prize per user, in memory only

	serviceDefs  []rules.Attrs
	boxPrizes    map[string]rules.Attrs
	giftDefs     []rules.Attrs
	dailyRewards []rules.Attrs
	newsFeeds    map[string]rules.Attrs
	missions     map[string]rules.Attrs
	invest       investRules
	wonderIncome map[string]float64 // double-rent chance by wonder sku
	collectibles collectibleRules
}

func New(s *store.Store, r *rules.Rules, opts Options) *Service {
	svc := &Service{
		store: s, rules: r, upgradesPerDay: opts.UpgradesPerDay,
		now:        func() int64 { return time.Now().UnixMilli() },
		random:     rand.Float64,
		doubleRent: map[int64]bool{},
	}
	if svc.upgradesPerDay == 0 {
		svc.upgradesPerDay = visitorUpgradesPerDay
	}
	svc.serviceDefs = r.Definitions("servicesDefinitions.xml")
	svc.boxPrizes = bySku(r.Definitions("boxPrizeDefinition.xml"))
	svc.giftDefs = r.Definitions("giftDefinitions.xml")
	svc.dailyRewards = r.Definitions("dailyRewardsDefinitions.xml")
	svc.newsFeeds = bySku(r.Definitions("newsFeedsDefinitions.xml"))
	svc.missions = bySku(r.Missions)
	svc.invest = loadInvest(r)
	svc.wonderIncome = loadWonderIncome(r)
	svc.collectibles = loadCollectibleRules(r)
	return svc
}

func bySku(defs []rules.Attrs) map[string]rules.Attrs {
	m := map[string]rules.Attrs{}
	for _, d := range defs {
		m[d["sku"]] = d
	}
	return m
}

// reply is one response packet; an empty cmd means the name of the request.
type reply struct {
	cmd string
	dat any
}

type handler func(s *Service, user int64, name string, dat any) []reply

func one(dat any) []reply { return []reply{{dat: dat}} }

func status(success string) *jsn.Object { return jsn.Obj("success", success) }

func constant(dat func() *jsn.Object) handler {
	return func(*Service, int64, string, any) []reply { return one(dat()) }
}

// document answers a plain read of a stored document.
func document(tag string) handler {
	return func(s *Service, user int64, _ string, _ any) []reply { return one(save.ForClient(s.get(user, tag))) }
}

// mutation applies the payload, bumps the session sync and echoes the payload, followed by the side-effect packets.
func mutation(apply func(s *Service, user int64, payload *jsn.Object) []reply) handler {
	return func(s *Service, user int64, _ string, dat any) []reply {
		extra := apply(s, user, jsn.AsObject(dat))
		s.bumpSync(user)
		return append(one(dat), extra...)
	}
}

var errNoPayload = errors.New("command has no _dat")

// needPayload makes a missing or null _dat an error.
func needPayload(h handler) handler {
	return func(s *Service, user int64, name string, dat any) []reply {
		if jsn.Nullish(dat) {
			panic(errNoPayload)
		}
		return h(s, user, name, dat)
	}
}

var ping = constant(func() *jsn.Object { return jsn.Obj() })

var commands = map[string]handler{
	"ping":                               ping,
	"empty":                              ping,
	"get_customizer_info":                document(store.Customizer),
	"get_friends_list":                   document(store.Friends),
	"get_neighbor_list":                  document(store.Neighbors),
	"get_help_building_list":             document(store.Help),
	"get_unlocked_items_list":            document(store.Unlocked),
	"get_limited_edition_items_list":     document(store.LimitedEdition),
	"get_storage_list":                   document(store.Storage),
	"get_partners_list":                  document(store.Partners),
	"get_game_config":                    document(store.GameConfig),
	"get_neighbor_info":                  constant(func() *jsn.Object { return jsn.Obj("neighborList", jsn.Arr()) }),
	"load_success":                       constant(func() *jsn.Object { return status("true") }),
	"get_welcome_progress":               (*Service).welcomeProgress,
	"get_world":                          (*Service).getWorld,
	"update_profile":                     mutation((*Service).updateProfile),
	"update_money":                       mutation((*Service).updateMoney),
	"update_item":                        needPayload(mutation((*Service).updateItem)),
	"update_map":                         needPayload(mutation((*Service).updateMap)),
	"update_plots":                       needPayload(mutation((*Service).updatePlots)),
	"update_next_rent":                   needPayload(mutation((*Service).updateNextRent)),
	"get_collectibles_list":              (*Service).collectiblesList,
	"get_friends_collectible_sents_list": (*Service).collectiblePendingList,
	"ask_collectible":                    needPayload((*Service).collectibleCommand),
	"update_collectible":                 needPayload((*Service).collectibleCommand),
	"get_upgrades_list":                  (*Service).upgradesList,
	"add_upgrade_item":                   mutation((*Service).addUpgrade),
	"get_daily_rewards_info":             (*Service).dailyRewardsInfo,
	"update_daily_reward":                (*Service).updateDailyReward,
	"get_investments_list":               (*Service).investmentsList,
	"update_missions":                    mutation((*Service).updateMissions),
	"update_pollmanager":                 mutation((*Service).updatePollManager),
	"ask_for_help":                       (*Service).noop,
	"ask_for_cash":                       (*Service).noop,
	"postReward":                         (*Service).noop,
	"invest_on_friend":                   (*Service).noop,
	"invest_on_friend_reminder":          (*Service).noop,
	"invest_get_inversion":               (*Service).noop,
	"invest_cancel":                      (*Service).noop,
	"invest_results":                     (*Service).noop,
}

func packet(cmd string, dat any, sync int64) *jsn.Object {
	if jsn.Nullish(dat) {
		dat = nil
	}
	return jsn.Obj("_cmd", cmd, "_dat", dat, "_sync", sync)
}

// Handle returns the response packets of one cmdList entry. It never fails: a failing command answers offlineError,
// and what it wrote before failing is kept.
func (s *Service) Handle(user int64, entry *jsn.Object) (out []any) {
	name, _ := entry.Get("_cmd").(string)
	defer func() {
		if e := recover(); e != nil {
			log.Printf("[game] Command handler failed for %s: %v", name, e)
			sync, err := s.store.Sync(user)
			if err != nil {
				sync = store.DefaultSync
			}
			out = []any{packet(name, jsn.Obj("success", "false", "ignored", "1", "offlineError", "1"), sync)}
		}
	}()
	h := commands[name]
	if h == nil {
		log.Printf("[game] unported command %s", name)
		h = constant(func() *jsn.Object { return jsn.Obj("success", "true", "ignored", "1") })
	}
	replies := h(s, user, name, entry.Get("_dat"))
	sync, err := s.store.Sync(user)
	check(err)
	for _, r := range replies {
		if r.cmd == "" {
			r.cmd = name
		}
		out = append(out, packet(r.cmd, r.dat, sync))
	}
	return out
}

// ---- store access: errors panic and are recovered by Handle / catch ----

func check(err error) {
	if err != nil {
		panic(err)
	}
}

// catch turns a panic raised by check into the returned error.
func catch(err *error) {
	if e := recover(); e != nil {
		if *err, _ = e.(error); *err == nil {
			panic(e)
		}
	}
}

func (s *Service) get(user int64, tag string) *jsn.Object {
	doc, err := s.store.Document(user, tag)
	check(err)
	return doc
}

func (s *Service) put(user int64, tag string, doc *jsn.Object) {
	check(s.store.SetDocument(user, tag, doc))
}

func (s *Service) bumpSync(user int64) { check(s.store.BumpSync(user)) }

func (s *Service) meta(key string) string {
	v, err := s.store.Meta(key)
	check(err)
	return v
}

func (s *Service) setMeta(key, value string) { check(s.store.SetMeta(key, value)) }

// ---- small helpers ----

func userKey(prefix string, user int64) string { return prefix + strconv.FormatInt(user, 10) }

func num(f float64) string { return jsn.FormatNumber(f) }

// finiteOr0 is Number(o[key] ?? 0), with 0 for anything that is not finite.
func finiteOr0(o *jsn.Object, key string) float64 {
	if v := o.Num(key, 0); jsn.Finite(v) {
		return v
	}
	return 0
}

// localeCompare orders sku / sid strings like the original server did: white space < punctuation < digits < letters
// (case-insensitive), and lowercase first on a tie.
func localeCompare(a, b string) int {
	const punct = "_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"
	weight := func(r rune) int {
		switch i := strings.IndexRune(punct, r); {
		case unicode.IsSpace(r):
			return 1
		case i >= 0:
			return 100 + i
		case r >= '0' && r <= '9':
			return 1000 + int(r)
		case r < 128 && unicode.IsLetter(r):
			return 2000 + int(unicode.ToLower(r))
		}
		return 10_000 + int(r)
	}
	if c := slices.CompareFunc([]rune(a), []rune(b), func(x, y rune) int { return weight(x) - weight(y) }); c != 0 {
		return c
	}
	return -strings.Compare(a, b) // same letters: the only difference is case, and lowercase sorts first
}
