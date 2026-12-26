package web

import (
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf16"

	"mcity/jsn"
	"mcity/store"
)

const advisorIDs = "100,101"

func packet(cmd string, dat *jsn.Object) *jsn.Object { return jsn.Obj("_cmd", cmd, "_dat", dat) }

// checksum is the client's getChk: 23*sum + unit over the UTF-16 units, wrapping at 32 bits.
func checksum(s string) int32 {
	sum := int32(317)
	for _, unit := range utf16.Encode([]rune(s)) {
		sum = sum*23 + int32(unit)
	}
	return sum
}

func envelope(callID string, list []any, msgCount float64, sync int64) string {
	commands := jsn.Text(jsn.Obj("list", jsn.Arr(list...), "_msgCount", msgCount, "_sync", sync))
	return fmt.Sprintf("<Response service=\"Command\" call_id=\"%s\">\n  <response_code>0</response_code>\n  <data>\n    <chk>%d</chk>\n    <commands><![CDATA[%s]]></commands>\n  </data>\n</Response>",
		callID, checksum(commands), commands)
}

// parseData reads the JSON of the "data" form field; anything unreadable is an empty object.
func parseData(body *jsn.Object) *jsn.Object {
	o, err := jsn.ParseObject(body.StrOr("data", "{}"))
	if err != nil {
		return jsn.Obj()
	}
	return o
}

// commandList keeps the _cmdList entries that are objects with a string _cmd.
func commandList(payload *jsn.Object) (entries []*jsn.Object, names []string) {
	for _, v := range payload.Array("_cmdList").List() {
		entry := jsn.AsObject(v)
		if name, ok := entry.Get("_cmd").(string); ok {
			entries, names = append(entries, entry), append(names, name)
		}
	}
	return entries, names
}

// messageCount is the _msgCount to echo, -1 when it is not a number.
func messageCount(payload *jsn.Object) float64 {
	v := payload.Get("_msgCount")
	if jsn.Nullish(v) {
		return -1
	}
	if n := jsn.ToNumber(v); jsn.Finite(n) {
		return n
	}
	return -1
}

// gameRequest is POST /Game. uid and sig are not checked: there is one local player.
func (a *app) gameRequest(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	var response string
	err := a.withUser(func(user store.User) (err error) {
		switch cmd := body.Str("cmd"); cmd {
		case "login":
			response, err = a.login(user)
		case "payments":
			response, err = a.payment(user, parseData(body))
		case "cmdList":
			payload := parseData(body)
			entries, names := commandList(payload)
			log.Printf("[game] cmdList %s", strings.Join(names, ", "))
			var list []any
			for _, entry := range entries {
				list = append(list, a.game.Handle(user.ID, entry)...)
			}
			var sync int64
			sync, err = a.store.Sync(user.ID)
			response = envelope("cmdList", list, messageCount(payload), sync)
		default:
			if cmd == "" {
				cmd = "noop"
			}
			var sync int64
			sync, err = a.store.Sync(user.ID)
			response = envelope("cmdList", []any{packet(cmd, jsn.Obj("success", "true", "ignored", "1", "unsupportedRoot", "1"))}, -1, sync)
		}
		return err
	})
	if err != nil {
		failed(w, err)
		return
	}
	reply(w, http.StatusOK, xmlType, response)
}

func (a *app) login(user store.User) (string, error) {
	token, err := a.store.StartSession(user.ID)
	if err != nil {
		return "", err
	}
	log.Print("[game] login accepted")
	ok := packet("logOK", jsn.Obj("userId", user.ID, "userExtId", user.ExtID, "advisorId", advisorIDs,
		"token", token, "currentServerTime", time.Now().UnixMilli()))
	ok.Set("_sync", store.DefaultSync)
	return envelope("login", []any{ok}, -1, store.DefaultSync), nil
}

func (a *app) payment(user store.User, payment *jsn.Object) (string, error) {
	awarded, err := a.game.OfflinePayment(user.ID, payment)
	if err != nil {
		return "", err
	}
	if awarded > 0 {
		if err := a.store.BumpSync(user.ID); err != nil {
			return "", err
		}
	}
	sync, err := a.store.Sync(user.ID)
	if err != nil {
		return "", err
	}
	command := packet("payments", jsn.Obj("success", "1", "unavailableOffline", "1", "privateServerFreePurchase", "1",
		"awardedGold", jsn.FormatNumber(awarded)))
	return envelope("cmdList", []any{command}, -1, sync), nil
}
