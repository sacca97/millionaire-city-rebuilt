package web

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"mcity/game"
	"mcity/jsn"
	"mcity/store"
)

var npcFallbackNames = [3]string{"Ronald", "Cindy", "Sheik"}

// facebook is the stand-in for the Facebook Graph and REST APIs that the original Flash client calls.
func (a *app) facebook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Powered-By", "Express")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		notFound(w, r)
		return
	}
	switch routeOf(r.URL.Path) {
	case "/crossdomain.xml":
		reply(w, http.StatusOK, xmlType, "<!DOCTYPE cross-domain-policy SYSTEM \"http://www.macromedia.com/xml/dtds/cross-domain-policy.dtd\">\n<cross-domain-policy>\n  <site-control permitted-cross-domain-policies=\"all\" />\n  <allow-access-from domain=\"*\" secure=\"true\" />\n</cross-domain-policy>")
	case "/me/friends":
		// The original client always sends access_token; a bare probe gets an empty list.
		data := jsn.Arr()
		if r.URL.Query().Has("access_token") {
			for _, id := range game.NPCFriendIDs {
				data.Push(jsn.Obj("id", id))
			}
		}
		replyJSON(w, http.StatusOK, jsn.Obj("data", data))
	case "/method/friends.getappusers":
		replyJSON(w, http.StatusOK, jsn.Arr())
	case "/method/users.getinfo":
		a.usersInfo(w, r)
	case "/method/pages.isfan":
		replyJSON(w, http.StatusOK, true)
	default:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) == 2 && parts[0] != "" && strings.EqualFold(parts[1], "picture") {
			a.userPicture(w, r, parts[0])
			return
		}
		notFound(w, r)
	}
}

// npcName is the name of the NPC friend with this Facebook-style id, "" for others.
func (a *app) npcName(id string) string {
	i := slices.Index(game.NPCFriendIDs[:], id)
	if i < 0 {
		return ""
	}
	if defs := a.rules.Definitions("NPCDefinitions.xml"); i < len(defs) && defs[i]["name"] != "" {
		return defs[i]["name"]
	}
	return npcFallbackNames[i]
}

func (a *app) usersInfo(w http.ResponseWriter, r *http.Request) {
	var userName, version string
	if err := a.withUser(func(user store.User) (err error) {
		if userName, _, err = a.names(user); err != nil {
			return err
		}
		version, err = a.pictureVersion()
		return err
	}); err != nil {
		failed(w, err)
		return
	}
	list := jsn.Arr()
	for _, uid := range strings.Split(strings.Join(r.URL.Query()["uids"], ","), ",") {
		if uid = jsn.Trim(uid); uid == "" {
			continue
		}
		name, picture := fmt.Sprintf("Friend %d", len(list.Items)+1), "https://graph.facebook.com/100/picture"
		if uid == a.cfg.UserID {
			name, picture = userName, "https://graph.facebook.com/"+uid+"/picture?v="+url.QueryEscape(version)
		} else if npc := a.npcName(uid); npc != "" {
			name, picture = npc, "https://graph.facebook.com/"+uid+"/picture"
		}
		list.Push(jsn.Obj("uid", uid, "first_name", name, "last_name", "", "pic_square", picture, "locale", "en_US"))
	}
	w.Header().Set("Cache-Control", "no-store")
	replyJSON(w, http.StatusOK, list)
}

func (a *app) userPicture(w http.ResponseWriter, r *http.Request, id string) {
	if name := a.npcName(id); name != "" {
		if parts, ok := segments(name+".png", true); ok {
			if file := under(a.cfg.dataPath("Assets", "npcs"), parts); isFile(file) {
				sendFile(w, r, file, "no-store", "image/png")
				return
			}
		}
	}
	if id == a.cfg.UserID {
		var path, mime string
		if err := a.withUser(func(store.User) (err error) {
			path, mime, err = a.picture()
			return err
		}); err != nil {
			failed(w, err)
			return
		}
		if path != "" {
			sendFile(w, r, path, "no-store", mime)
			return
		}
	}
	sendGIF(w)
}
