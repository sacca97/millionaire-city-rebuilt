package web

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"mcity/jsn"
	"mcity/save"
	"mcity/store"
)

const (
	nameMaxUnits     = 32
	pictureMaxBytes  = 2 * 1024 * 1024
	adjustmentMax    = 999_999_999
	defaultUserName  = "Mayor"
	pictureMimeMeta  = "local_profile_picture_mime"
	pictureStampMeta = "local_profile_picture_version"
)

var (
	pictureTypes      = []string{"image/gif", "image/jpeg", "image/png", "image/webp"}
	errProfileMissing = errors.New("Player profile is missing from the save.")

	// A 1x1 transparent GIF.
	transparentGIF, _ = base64.StdEncoding.DecodeString("R0lGODlhAQABAIABAP///wAAACwAAAAAAQABAAACAkQBADs=")
)

// sanitizeName drops control characters, collapses white space and cuts at 32 UTF-16 units.
func sanitizeName(value, fallback string) string {
	value = strings.Map(func(r rune) rune {
		if r <= 0x1F || r == 0x7F {
			return -1
		}
		return r
	}, value)
	value = strings.Join(strings.FieldsFunc(value, jsn.IsSpace), " ")
	units := 0
	for i, r := range value {
		if units += utf16.RuneLen(r); units > nameMaxUnits {
			value = value[:i]
			break
		}
	}
	if value == "" {
		return fallback
	}
	return value
}

func localError(w http.ResponseWriter, status int, err error) {
	if status >= http.StatusInternalServerError {
		log.Printf("[mcity] Request failed: %v", err)
	}
	replyJSON(w, status, jsn.Obj("ok", false, "error", err.Error()))
}

// localJSON runs fn in one transaction and answers its result.
func (a *app) localJSON(w http.ResponseWriter, fn func(user store.User) (*jsn.Object, error)) {
	var result *jsn.Object
	err := a.withUser(func(user store.User) (err error) {
		result, err = fn(user)
		return err
	})
	if err != nil {
		localError(w, http.StatusInternalServerError, err)
		return
	}
	replyJSON(w, http.StatusOK, result)
}

// ---- profile ----

// names are the player and city name; call inside a transaction.
func (a *app) names(user store.User) (userName, cityName string, err error) {
	universe, err := a.store.Document(user.ID, store.Universe)
	if err != nil {
		return "", "", err
	}
	profile := save.Profile(universe)
	return sanitizeName(profile.StrOr("userName", user.Name), defaultUserName),
		sanitizeName(profile.StrOr("cityname", save.DefaultCityName), save.DefaultCityName), nil
}

func (a *app) picturePath() string {
	return filepath.Join(filepath.Dir(a.cfg.DBPath), "profile-picture")
}

// picture is the stored profile picture, path "" when there is none; call inside a transaction.
func (a *app) picture() (path, mime string, err error) {
	mime, err = a.store.Meta(pictureMimeMeta)
	if err != nil || !slices.Contains(pictureTypes, mime) || !isFile(a.picturePath()) {
		return "", "", err
	}
	return a.picturePath(), mime, nil
}

func (a *app) pictureVersion() (string, error) {
	version, err := a.store.Meta(pictureStampMeta)
	if err != nil || version != "" {
		return version, err
	}
	if info, err := os.Stat(a.picturePath()); err == nil {
		return strconv.FormatInt(info.ModTime().UnixMilli(), 10), nil
	}
	return "default", nil
}

func (a *app) profileResponse(user store.User) (*jsn.Object, error) {
	userName, cityName, err := a.names(user)
	if err != nil {
		return nil, err
	}
	picture, _, err := a.picture()
	if err != nil {
		return nil, err
	}
	version, err := a.pictureVersion()
	if err != nil {
		return nil, err
	}
	return jsn.Obj("ok", true, "userName", userName, "cityName", cityName,
		"hasProfilePicture", picture != "", "profilePictureUrl", "/local/profile-picture?v="+version), nil
}

func (a *app) getProfile(w http.ResponseWriter) { a.localJSON(w, a.profileResponse) }

func parsePicture(dataURL string) (mime string, data []byte, err error) {
	head, encoded, _ := strings.Cut(jsn.Trim(dataURL), ",")
	mime, prefixed := strings.CutPrefix(strings.ToLower(head), "data:")
	mime, suffixed := strings.CutSuffix(mime, ";base64")
	bad := func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("+/=\r\n", r))
	}
	if !prefixed || !suffixed || !slices.Contains(pictureTypes, mime) || encoded == "" || strings.ContainsFunc(encoded, bad) {
		return "", nil, errors.New("Profile picture must be a PNG, JPEG, GIF, or WebP image.")
	}
	// The decoder skips line breaks itself.
	data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "=\r\n"))
	if err != nil || len(data) == 0 || len(data) > pictureMaxBytes {
		return "", nil, errors.New("Profile picture must be between 1 byte and 2 MB.")
	}
	if !magicMatches(data, mime) {
		return "", nil, errors.New("Profile picture data does not match its image type.")
	}
	return mime, data, nil
}

func magicMatches(data []byte, mime string) bool {
	has := func(at int, magic string) bool { return len(data) >= at && bytes.HasPrefix(data[at:], []byte(magic)) }
	switch mime {
	case "image/png":
		return has(0, "\x89PNG\r\n\x1a\n")
	case "image/jpeg":
		return has(0, "\xff\xd8\xff")
	case "image/gif":
		return has(0, "GIF87a") || has(0, "GIF89a")
	}
	return has(0, "RIFF") && has(8, "WEBP")
}

func (a *app) postProfile(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	// Validate before anything is written.
	clearPicture := body.Get("clearProfilePicture") == true || body.Get("clearProfilePicture") == "true"
	var mime string
	var picture []byte
	if s, ok := body.Get("profilePictureDataUrl").(string); ok && !clearPicture && jsn.Trim(s) != "" {
		var err error
		if mime, picture, err = parsePicture(s); err != nil {
			localError(w, http.StatusBadRequest, err)
			return
		}
	}
	a.localJSON(w, func(user store.User) (*jsn.Object, error) {
		userName, cityName, err := a.names(user)
		if err != nil {
			return nil, err
		}
		if body.Has("userName") {
			userName = sanitizeName(body.Str("userName"), defaultUserName)
		}
		if body.Has("cityName") {
			cityName = sanitizeName(body.Str("cityName"), save.DefaultCityName)
		}
		if err := a.store.SetUserName(userName); err != nil {
			return nil, err
		}
		user.Name = userName
		universe, err := a.store.Document(user.ID, store.Universe)
		if err != nil {
			return nil, err
		}
		if profile := save.Profile(universe); profile != nil {
			profile.Set("userName", userName)
			profile.Set("cityname", cityName)
			profile.Set("cityNameCodes", save.EncodeCodes(cityName))
			if err := a.store.SetDocument(user.ID, store.Universe, universe); err != nil {
				return nil, err
			}
		}
		if clearPicture || picture != nil {
			if err := a.storePicture(mime, picture); err != nil {
				return nil, err
			}
		}
		return a.profileResponse(user)
	})
}

// storePicture writes the picture, or removes it when data is nil.
func (a *app) storePicture(mime string, data []byte) error {
	path := a.picturePath()
	if data == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := a.store.DeleteMeta(pictureMimeMeta); err != nil {
			return err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
		if err := a.store.SetMeta(pictureMimeMeta, mime); err != nil {
			return err
		}
	}
	return a.store.SetMeta(pictureStampMeta, strconv.FormatInt(time.Now().UnixMilli(), 10))
}

func (a *app) profilePicture(w http.ResponseWriter, r *http.Request) {
	var path, mime string
	if err := a.withUser(func(store.User) (err error) {
		path, mime, err = a.picture()
		return err
	}); err != nil {
		localError(w, http.StatusInternalServerError, err)
		return
	}
	if path != "" {
		sendFile(w, r, path, "no-store", mime)
		return
	}
	sendGIF(w)
}

func sendGIF(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	reply(w, http.StatusOK, "image/gif", string(transparentGIF))
}

// ---- resources ----

// wholeNumber is a stored amount as a whole number, never negative.
func wholeNumber(f float64) float64 {
	if !jsn.Finite(f) {
		return 0
	}
	return math.Max(0, math.Floor(f))
}

func amount(profile *jsn.Object, key string) float64 { return wholeNumber(profile.Num(key, 0)) }

// levelBounds are the experience needed for this level and for the next one.
func levelBounds(level float64, thresholds []float64) (low, high float64) {
	if len(thresholds) == 0 {
		return 0, 0
	}
	n := int(math.Min(math.Max(1, level), float64(len(thresholds))))
	low = wholeNumber(thresholds[n-1])
	return low, math.Max(low, wholeNumber(thresholds[min(n, len(thresholds)-1)]))
}

func (a *app) resources(user store.User) (*jsn.Object, error) {
	universe, err := a.store.Document(user.ID, store.Universe)
	if err != nil {
		return nil, err
	}
	p := save.Profile(universe)
	if p == nil {
		return nil, errProfileMissing
	}
	xp := amount(p, "exp")
	level := math.Max(amount(p, "level"), a.rules.Level(xp))
	low, high := levelBounds(level, a.rules.LevelXP)
	return jsn.Obj("ok", true, "money", amount(p, "DCCoins"), "gold", amount(p, "DCCash"), "paidGold", amount(p, "DCCashPaid"),
		"xp", xp, "level", level, "minXp", low, "maxXp", high, "companyValue", amount(p, "companyValue")), nil
}

func (a *app) getResources(w http.ResponseWriter) { a.localJSON(w, a.resources) }

func checkAdjustment(resource string, delta float64) error {
	switch {
	case !jsn.Finite(delta) || delta != math.Trunc(delta) || delta == 0:
		return errors.New("Adjustment must be a non-zero whole number.")
	case math.Abs(delta) > adjustmentMax:
		return errors.New("Adjustment must be between -999999999 and 999999999.")
	case resource != "money" && resource != "gold" && resource != "xp":
		return errors.New("Resource must be money, gold, or xp.")
	}
	return nil
}

func (a *app) adjustResources(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	resource := strings.ToLower(jsn.Trim(body.Str("resource")))
	delta := jsn.ToNumber(body.Get("delta"))
	if err := checkAdjustment(resource, delta); err != nil {
		localError(w, http.StatusBadRequest, err)
		return
	}
	a.localJSON(w, func(user store.User) (*jsn.Object, error) {
		universe, err := a.store.Document(user.ID, store.Universe)
		if err != nil {
			return nil, err
		}
		p := save.Profile(universe)
		if p == nil {
			return nil, errProfileMissing
		}
		set := func(key string, v float64) { p.Set(key, jsn.FormatNumber(v)) }
		switch resource {
		case "money":
			previous := amount(p, "DCCoins")
			money := wholeNumber(previous + delta)
			set("DCCoins", money)
			set("companyValue", wholeNumber(amount(p, "companyValue")+money-previous))
		case "gold":
			previous := amount(p, "DCCash")
			gold := wholeNumber(previous + delta)
			paid := wholeNumber(amount(p, "DCCashPaid") + delta)
			set("DCCash", gold)
			set("DCCashPaid", math.Min(gold, paid))
			set("companyValue", wholeNumber(amount(p, "companyValue")+(gold-previous)*a.rules.CashToCoins))
		case "xp":
			xp := wholeNumber(amount(p, "exp") + delta)
			level := a.rules.Level(xp)
			if delta > 0 {
				level = math.Max(level, amount(p, "level"))
			}
			set("exp", xp)
			set("level", level)
		}
		if err := a.store.SetDocument(user.ID, store.Universe, universe); err != nil {
			return nil, err
		}
		return a.resources(user)
	})
}

func (a *app) npcInvest(w http.ResponseWriter) {
	a.localJSON(w, func(user store.User) (*jsn.Object, error) { return a.game.InvestInNPCs(user.ID) })
}

// ---- VIP club e-mail flag ----

func (a *app) submitVIPEmail(w http.ResponseWriter) {
	err := a.withUser(func(user store.User) error {
		universe, err := a.store.Document(user.ID, store.Universe)
		if err != nil {
			return err
		}
		profile := save.Profile(universe)
		if profile == nil || profile.Str("checkmail") == "2" { // 2 = confirmed
			return nil
		}
		profile.Set("checkmail", "1")
		return a.store.SetDocument(user.ID, store.Universe, universe)
	})
	if err != nil {
		failed(w, err)
		return
	}
	reply(w, http.StatusOK, xmlType, "<response><status>0</status></response>")
}

func (a *app) vipEmailSubmitted(w http.ResponseWriter) {
	answer := "0"
	err := a.withUser(func(user store.User) error {
		universe, err := a.store.Document(user.ID, store.Universe)
		if err != nil {
			return err
		}
		if save.Profile(universe).StrOr("checkmail", "0") != "0" {
			answer = "1"
		}
		return nil
	})
	if err != nil {
		failed(w, err)
		return
	}
	reply(w, http.StatusOK, plainType, answer)
}
