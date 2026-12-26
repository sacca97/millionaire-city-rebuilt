package web

import (
	_ "embed"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"mcity/jsn"
	"mcity/store"
)

//go:embed static/launcher.html
var launcherTemplate string

const launcherCSP = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; object-src 'self'; connect-src 'self' https://graph.facebook.com https://api.facebook.com; frame-src 'self'; child-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Keeps the JSON inside the <script> element.
var escapeScript = strings.NewReplacer("<", `\u003c`, ">", `\u003e`, "&", `\u0026`, "\u2028", `\u2028`, "\u2029", `\u2029`).Replace

// URLSearchParams keeps "*" and escapes "~", unlike QueryEscape.
var formFix = strings.NewReplacer("%2A", "*", "~", "%7E")

func formEncode(s string) string { return formFix.Replace(url.QueryEscape(s)) }

func (a *app) launcher(w http.ResponseWriter, r *http.Request) {
	var profile *jsn.Object
	if err := a.withUser(func(user store.User) (err error) {
		profile, err = a.profileResponse(user)
		return err
	}); err != nil {
		failed(w, err)
		return
	}
	query := r.URL.Query()
	flag := func(param, env string) string {
		if slices.Contains([]string{"1", "true", "yes"}, strings.ToLower(query.Get(param))) || os.Getenv(env) == "1" {
			return "1"
		}
		return "0"
	}
	appURL := "https://127.0.0.1:" + strconv.Itoa(a.cfg.HTTPSPort)
	assets := appURL + "/mcity/0.501/Datas/"
	debug := flag("debug", "MCITY_SWF_DEBUG")
	const facebookAppID = "315455798286"
	params := []string{
		"token", "bootstrap-token", "uid", a.cfg.UserID, "env", "private", "fan_page_id", facebookAppID,
		"oauth_token", "local-oauth-token", "facebook_app_id", facebookAppID, "server", appURL, "data", assets,
		"game_version", "0.501", "wcrm_env", "2", "wcrm_user", a.cfg.UserID, "wcrm_server", appURL, "wcrm_visible_at", "0",
		"swf_version", "0", "lang", a.cfg.Lang, "fed_currency_id", "9", "fed_url", appURL, "fed_game_id", "Dollar_Facebook",
		"fed_payments", "0", "fed_post_payment_url", appURL + "/launcher", "analytics_code", "null",
		"useFrictionlessFacebookCredits", "false", "bartUrl", appURL, "allFriendsAreNeighbors", "0",
		"debugMode", debug, "climateMode", flag("climate", "MCITY_USE_CLIMATE"),
		"oldItemDesigns", flag("oldItems", "MCITY_OLD_ITEM_DESIGNS"), "console", debug,
	}
	var flashVars []string
	for i := 0; i+1 < len(params); i += 2 {
		flashVars = append(flashVars, formEncode(params[i])+"="+formEncode(params[i+1]))
	}
	userName, cityName, picture := profile.Str("userName"), profile.Str("cityName"), profile.Str("profilePictureUrl")
	bootstrap := jsn.Obj("userName", userName, "cityName", cityName, "profilePictureUrl", picture)
	page := strings.NewReplacer(
		"{{APP_URL}}", appURL,
		"{{ASSETS}}", assets,
		"{{FLASHVARS}}", strings.Join(flashVars, "&"),
		"{{BOOTSTRAP}}", escapeScript(jsn.Text(bootstrap)),
		"{{USER_NAME}}", escapeHTML(userName),
		"{{CITY_NAME}}", escapeHTML(cityName),
		"{{PIC_URL}}", escapeHTML(picture),
	).Replace(launcherTemplate)

	h := w.Header()
	h.Set("Content-Security-Policy", launcherCSP)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	reply(w, http.StatusOK, htmlType, page)
}
