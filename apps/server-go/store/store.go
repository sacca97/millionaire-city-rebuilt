// Package store keeps the player's save in a SQLite file.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"mcity/jsn"
	"mcity/rules"
	"mcity/save"
)

const (
	DefaultUserID    int64 = 1
	DefaultUserExtID       = "100000000000001"
	DefaultSync      int64 = 1
)

// Document tags.
const (
	Universe           = "universe"
	Customizer         = "crmpopups"
	Friends            = "friendList"
	Neighbors          = "neighborList"
	Help               = "helpList"
	Upgrades           = "upgradesList"
	Unlocked           = "unlockedList"
	LimitedEdition     = "limEdList"
	Storage            = "storageList"
	Collectibles       = "collectiblesList"
	CollectiblePending = "collectiblePendingList"
	DailyBonus         = "dailyBonusInfo"
	Partners           = "partnersList"
	Welcome            = "welcome"
	Investments        = "investmentsList"
	GameConfig         = "gameConfig"
	Fan                = "fan"
)

const (
	schemaVersionKey = "save_schema_version"
	schemaVersion    = "8"
	configVersionKey = "game_config_defaults_version"
	configVersion    = "1"
)

type User struct {
	ID          int64
	ExtID, Name string
}

type docKey struct {
	user int64
	tag  string
}

// Store is the save file. Batch is the only entry point that locks; all other methods run inside it.
type Store struct {
	mu    sync.Mutex
	db    *database
	rules *rules.Rules

	// Parsed documents. Dropped when another process changed the file or a batch was rolled back.
	docs        map[docKey]*jsn.Object
	dataVersion int64

	// The repair of an unfinished tutorial must not run while the player is playing it, so only once per process.
	tutorialChecked bool
}

func Open(path string, r *rules.Rules) (*Store, error) {
	db, err := openDatabase(path)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, rules: r, docs: map[docKey]*jsn.Object{}}, nil
}

func (s *Store) Path() string { return s.db.path }

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.close()
}

// Batch runs fn in one transaction. An error or panic of fn, or a failed commit, undoes everything fn wrote.
func (s *Store) Batch(fn func() error) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.db.exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			s.db.rollback()
			clear(s.docs)
		}
	}()
	var version int64
	if _, err := s.db.row("PRAGMA data_version", nil, &version); err != nil {
		return err
	}
	if version != s.dataVersion {
		clear(s.docs)
		s.dataVersion = version
	}
	if err := fn(); err != nil {
		return err
	}
	if err := s.db.exec("COMMIT"); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	committed = true
	return nil
}

// ---- documents ----

var errInvalid = errors.New("invalid JSON")

// load returns the live cached document, or nil when there is none.
func (s *Store) load(user int64, tag string) (*jsn.Object, error) {
	key := docKey{user, tag}
	if doc := s.docs[key]; doc != nil {
		return doc, nil
	}
	var text string
	found, err := s.db.row("SELECT json FROM save_documents WHERE user_id = ? AND tag = ?", []any{user, tag}, &text)
	if err != nil || !found {
		return nil, err
	}
	doc, err := jsn.ParseObject(text)
	if err != nil {
		return nil, fmt.Errorf("document %s: %w: %v", tag, errInvalid, err)
	}
	s.docs[key] = doc
	return doc, nil
}

// OptionalDocument is a private copy of a document, nil when it is missing.
func (s *Store) OptionalDocument(user int64, tag string) (*jsn.Object, error) {
	doc, err := s.load(user, tag)
	return doc.Clone(), err
}

// Document is a private copy of a document. A missing one is created as in a new game.
func (s *Store) Document(user int64, tag string) (*jsn.Object, error) {
	doc, err := s.OptionalDocument(user, tag)
	if doc != nil || err != nil {
		return doc, err
	}
	owner, err := s.EnsureUser()
	if err != nil {
		return nil, err
	}
	for _, fresh := range save.FreshSave(owner.ExtID) {
		if fresh.Tag == tag {
			return fresh.Doc, s.SetDocument(user, tag, fresh.Doc)
		}
	}
	return nil, fmt.Errorf("unknown document %s", tag)
}

func (s *Store) SetDocument(user int64, tag string, doc *jsn.Object) error {
	err := s.db.exec("INSERT OR REPLACE INTO save_documents (user_id, tag, json, updated_at) VALUES (?, ?, ?, ?)",
		user, tag, jsn.Text(doc), isoNow())
	if err == nil {
		s.docs[docKey{user, tag}] = doc.Clone()
	}
	return err
}

// ---- meta ----

func (s *Store) Meta(key string) (value string, err error) {
	_, err = s.db.row("SELECT value FROM meta WHERE key = ?", []any{key}, &value)
	return value, err
}

func (s *Store) SetMeta(key, value string) error {
	return s.db.exec("INSERT OR REPLACE INTO meta (key, value, updated_at) VALUES (?, ?, ?)", key, value, isoNow())
}

func (s *Store) DeleteMeta(key string) error { return s.db.exec("DELETE FROM meta WHERE key = ?", key) }

// ---- session ----

func newToken() string {
	b := make([]byte, 16)
	rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

// StartSession gives the player a new token and restarts the sync counter.
func (s *Store) StartSession(user int64) (token string, err error) {
	token, now := newToken(), isoNow()
	return token, s.db.exec(`INSERT INTO sessions (user_id, token, sync, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET token = excluded.token, sync = excluded.sync, updated_at = excluded.updated_at`,
		user, token, DefaultSync, now, now)
}

// Sync is the number the client uses to notice that its state is stale.
func (s *Store) Sync(user int64) (int64, error) {
	sync := DefaultSync
	_, err := s.db.row("SELECT sync FROM sessions WHERE user_id = ?", []any{user}, &sync)
	return sync, err
}

func (s *Store) BumpSync(user int64) error {
	now := isoNow()
	return s.db.exec(`INSERT INTO sessions (user_id, token, sync, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET sync = sync + 1, updated_at = excluded.updated_at`,
		user, newToken(), DefaultSync+1, now, now)
}

// ---- user and save repair ----

// EnsureUser returns the player. It creates the save on first use and repairs an old or damaged one.
func (s *Store) EnsureUser() (User, error) {
	u := User{ID: DefaultUserID}
	found, err := s.db.row("SELECT ext_id, name FROM users WHERE id = ?", []any{u.ID}, &u.ExtID, &u.Name)
	if err != nil {
		return u, err
	}
	if found {
		return u, s.repair(u)
	}
	u.ExtID, u.Name = DefaultUserExtID, "Mayor"
	if err := s.db.exec("INSERT INTO users (id, ext_id, name, created_at) VALUES (?, ?, ?, ?)", u.ID, u.ExtID, u.Name, isoNow()); err != nil {
		return u, err
	}
	if err := s.seed(u); err != nil {
		return u, err
	}
	s.tutorialChecked = true
	_, err = s.StartSession(u.ID)
	return u, err
}

func (s *Store) SetUserName(name string) error {
	return s.db.exec("UPDATE users SET name = ? WHERE id = ?", name, DefaultUserID)
}

func (s *Store) seed(u User) error {
	for _, fresh := range save.FreshSave(u.ExtID) {
		if err := s.SetDocument(u.ID, fresh.Tag, fresh.Doc); err != nil {
			return err
		}
	}
	return errors.Join(s.SetMeta(schemaVersionKey, schemaVersion), s.SetMeta(configVersionKey, configVersion))
}

// reset backs up the save and starts a new game. universe, when given, is the old city: its gold is kept, as it was paid for.
func (s *Store) reset(u User, reason string, universe *jsn.Object) error {
	path, err := s.db.backup(reason)
	if err != nil {
		return fmt.Errorf("backup before reset: %w", err)
	}
	log.Printf("[mcity] Backed up the save to %s before resetting it (%s).", path, reason)
	if err := s.seed(u); err != nil {
		return err
	}
	old := save.Profile(universe)
	cash := math.Max(0, jsn.OrZero(old.Num("DCCash", 0)))
	paid := math.Max(0, jsn.OrZero(old.Num("DCCashPaid", 0)))
	if cash == 0 && paid == 0 {
		return nil
	}
	fresh, err := s.Document(u.ID, Universe)
	if err != nil {
		return err
	}
	profile := save.Profile(fresh)
	profile.Set("DCCash", jsn.FormatNumber(cash))
	profile.Set("DCCashPaid", jsn.FormatNumber(paid))
	profile.Set("companyValue", jsn.FormatNumber(save.StarterCompanyValue+cash*s.rules.CashToCoins))
	return s.SetDocument(u.ID, Universe, fresh)
}

// RestartTutorial starts a new game but keeps the gold.
func (s *Store) RestartTutorial(user int64) error {
	u, err := s.EnsureUser()
	if err != nil {
		return err
	}
	universe, err := s.Document(user, Universe)
	if err != nil {
		return err
	}
	return s.reset(u, "restart-tutorial", universe)
}

func (s *Store) repair(u User) error {
	universe, err := s.OptionalDocument(u.ID, Universe)
	config, err2 := s.OptionalDocument(u.ID, GameConfig)
	switch err := errors.Join(err, err2); {
	case errors.Is(err, errInvalid):
		return s.reset(u, "invalid-save-json", universe)
	case err != nil:
		return err
	case universe == nil || config == nil:
		return s.reset(u, "missing-save-documents", universe)
	case !validUniverse(universe) || !validConfig(config):
		return s.reset(u, "incompatible-save-schema", universe)
	}

	changed := save.NormalizeCompletedTutorial(s.rules, universe, time.Now().UnixMilli())
	if !s.tutorialChecked {
		s.tutorialChecked = true
		if save.Profile(universe).Str("tutorialEnd") != "1" {
			if hasBuildings(universe) {
				return s.reset(u, "incomplete-tutorial-reset", universe)
			}
			changed = save.NormalizeIncompleteTutorial(universe) || changed
		}
	}
	if changed {
		if err := s.SetDocument(u.ID, Universe, universe); err != nil {
			return err
		}
	}

	// Early versions started muted by mistake.
	version, err := s.Meta(configVersionKey)
	if err != nil {
		return err
	}
	if version != configVersion {
		if config.Str("music") == "0" && config.Str("sound") == "0" && config.Str("quality") == "1" {
			config.Set("music", "1")
			config.Set("sound", "1")
			if err := s.SetDocument(u.ID, GameConfig, config); err != nil {
				return err
			}
		}
		if err := s.SetMeta(configVersionKey, configVersion); err != nil {
			return err
		}
	}

	version, err = s.Meta(schemaVersionKey)
	if err != nil || version == schemaVersion {
		return err
	}
	log.Printf("[mcity] Migrated the save from schema %q to %s.", version, schemaVersion)
	return s.SetMeta(schemaVersionKey, schemaVersion)
}

func validUniverse(universe *jsn.Object) bool {
	profile := save.Profile(universe)
	if profile == nil || save.Company(universe, "whose", "0") == nil || save.Company(universe, "whose", "1") == nil || save.Map(universe) == nil {
		return false
	}
	// No plots during the tutorial, then a 5x5 or 6x6 grid.
	plots, ok := save.Child(profile.Array("Profile"), "Plots").Get("type").(string)
	count := strings.Count(plots, ",") + 1
	return ok && (plots == "" || count == 25 || count == 36)
}

func validConfig(config *jsn.Object) bool {
	for _, key := range []string{"music", "sound", "quality"} {
		if _, ok := config.Get(key).(string); !ok {
			return false
		}
	}
	return true
}

// hasBuildings reports buildings the client can't handle when it starts the tutorial again.
func hasBuildings(universe *jsn.Object) bool {
	for _, v := range save.Company(universe, "whose", "0").Array("Company").List() {
		sku := jsn.AsObject(v).Str("sku")
		if save.Is(v, "Item") && (sku == "HeadQuarter" || strings.HasPrefix(sku, "houses_") || strings.HasPrefix(sku, "commerce_")) {
			return true
		}
	}
	return false
}
