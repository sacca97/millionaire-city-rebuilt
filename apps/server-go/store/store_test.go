package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"mcity/jsn"
	"mcity/rules"
	"mcity/save"
)

var testRules = rules.Load(rules.DataDir("../../.."))

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path, testRules)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func batch(t *testing.T, s *Store, fn func() error) {
	t.Helper()
	if err := s.Batch(fn); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, s *Store, tag string) (doc *jsn.Object) {
	t.Helper()
	batch(t, s, func() (err error) { doc, err = s.Document(DefaultUserID, tag); return })
	return doc
}

func ensure(t *testing.T, s *Store) {
	t.Helper()
	batch(t, s, func() error { _, err := s.EnsureUser(); return err })
}

func backups(s *Store) int {
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(s.Path()), "backups", "*.sqlite"))
	return len(files)
}

func TestSaveFromOldServer(t *testing.T) {
	file, err := os.ReadFile("testdata/ts-created.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "old.sqlite")
	if err := os.WriteFile(path, file, 0o644); err != nil {
		t.Fatal(err)
	}
	s := open(t, path)
	stored := map[string]string{}
	batch(t, s, func() error {
		for _, fresh := range save.FreshSave("") {
			var text string
			if found, err := s.db.row("SELECT json FROM save_documents WHERE tag = ?", []any{fresh.Tag}, &text); err != nil || !found {
				t.Errorf("%s: %v %v", fresh.Tag, found, err)
			}
			stored[fresh.Tag] = text
		}
		return nil
	})
	ensure(t, s)
	for tag, want := range stored {
		if got := jsn.Text(get(t, s, tag)); tag != Universe && got != want {
			t.Errorf("%s changed:\n%s\n%s", tag, got, want)
		}
	}
	if backups(s) != 0 {
		t.Error("a valid old save was reset")
	}
}

func TestRollback(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "a b#c?d%20", "r.sqlite"))
	ensure(t, s)
	before := jsn.Text(get(t, s, Fan))
	write := func() {
		if err := s.SetDocument(DefaultUserID, Fan, jsn.Obj("x", 1)); err != nil {
			t.Error(err)
		}
	}
	failure := errors.New("failure")
	if err := s.Batch(func() error { write(); return failure }); err != failure {
		t.Error(err)
	}
	func() {
		defer func() { recover() }()
		s.Batch(func() error { write(); panic("x") })
	}()
	if got := jsn.Text(get(t, s, Fan)); got != before {
		t.Errorf("not rolled back: %s", got)
	}
	batch(t, s, func() error { write(); return nil })
	if got := jsn.Text(get(t, s, Fan)); got != `{"x":1}` {
		t.Errorf("not committed: %s", got)
	}
	if _, err := os.Stat(s.Path()); err != nil {
		t.Error("the file name was not taken literally:", err)
	}
}

func TestExternalWriteDropsCache(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "r.sqlite"))
	ensure(t, s)
	get(t, s, GameConfig)
	other, _ := sql.Open("sqlite", s.Path())
	defer other.Close()
	if _, err := other.Exec(`UPDATE save_documents SET json = '{"music":"7"}' WHERE tag = 'gameConfig'`); err != nil {
		t.Fatal(err)
	}
	if got := get(t, s, GameConfig).Str("music"); got != "7" {
		t.Errorf("stale cache: %s", got)
	}
}

func TestMissingDocumentKeepsTheRest(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "r.sqlite"))
	ensure(t, s)
	batch(t, s, func() error {
		universe, _ := s.Document(DefaultUserID, Universe)
		save.Profile(universe).Set("userName", "Kept")
		clear(s.docs)
		return errors.Join(s.SetDocument(DefaultUserID, Universe, universe), s.db.exec("DELETE FROM save_documents WHERE tag = 'fan'"))
	})
	if get(t, s, Fan) == nil || save.Profile(get(t, s, Universe)).Str("userName") != "Kept" {
		t.Error("restoring one document touched the others")
	}
}

func TestResetBacksUpAndKeepsGold(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "r.sqlite"))
	ensure(t, s)
	batch(t, s, func() error {
		universe, _ := s.Document(DefaultUserID, Universe)
		save.Profile(universe).Set("DCCash", "7")
		return errors.Join(s.SetDocument(DefaultUserID, Universe, universe), s.RestartTutorial(DefaultUserID))
	})
	if p := save.Profile(get(t, s, Universe)); p.Str("DCCash") != "7" || p.Str("companyValue") != "1140000" {
		t.Error(jsn.Text(p))
	}
	batch(t, s, func() error {
		if err := s.db.exec("UPDATE save_documents SET json = '{' WHERE tag = 'gameConfig'"); err != nil {
			return err
		}
		clear(s.docs)
		_, err := s.EnsureUser()
		return err
	})
	if get(t, s, GameConfig).Str("music") != "1" || backups(s) != 2 {
		t.Errorf("no repair or backup (%d backups)", backups(s))
	}
}
