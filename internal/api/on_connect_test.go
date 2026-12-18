package api

import (
	"encoding/json/v2"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOnConnectEditsAreAtomicPrivateAndBoundToOneDestination(t *testing.T) {
	r := startRig(t, Config{})
	r.joinLounge(t)
	server := httptest.NewServer(r.handler)
	defer server.Close()
	client := newBrowser(t, server, "")
	const path = "/api/networks/1"
	type plan struct {
		Revision string `json:"revision"`
		Enabled  bool   `json:"enabled"`
		Rows     []struct {
			ID       string `json:"id"`
			Template string `json:"template"`
			State    string `json:"state"`
		} `json:"rows"`
		Operator string `json:"operator"`
	}
	read := func() plan {
		t.Helper()
		a := client.call("GET", path, "")
		var settings struct {
			OnConnect *plan  `json:"onConnect"`
			Nick      string `json:"nick"`
		}
		if a.status != 200 || strings.Contains(a.body, "disposable-") || json.Unmarshal([]byte(a.body), &settings) != nil || settings.OnConnect == nil || settings.Nick != "reader" {
			t.Fatal("missing or unsafe network settings, or a partial save")
		}
		return *settings.OnConnect
	}
	edit := func(nick, address, change string, want int) {
		t.Helper()
		a := client.call("PUT", path, `{"nick":"`+nick+`","address":"`+address+`"`+change+`}`)
		if a.status != want || strings.Contains(a.body, "disposable-") {
			t.Fatalf("edit returned %d, want %d with no secrets", a.status, want)
		}
	}
	addr := r.irc.Addr()
	if p := read(); p.Enabled || len(p.Rows) != 0 || p.Operator != "none" {
		t.Fatal("existing network opted in")
	}
	const prefix = `,"onConnect":{"enabled":true,"rows":[`
	const oper = `{"text":"/oper alex ${secret:oper_password}"}`
	for _, text := range []string{"/quote OPER alex disposable-password", "/oper alex disposable-password", "/oper alex ${secret:other}", "/sajoin #only", "/mode #only +o", "/msg Gate ${secret:oper_password}", "/msg Gate ${secret:missing}", "/msg Gate key\nQUIT", "/msg #room hi", "/msg Gate,other hi", "/msg Gate " + strings.Repeat("x", 505)} {
		encoded, err := json.Marshal(text)
		if err != nil {
			t.Fatal(err)
		}
		edit("ignored", addr, prefix+`{"text":`+string(encoded)+`}]}`, 400)
	}
	edit("ignored", addr, prefix+oper+`],"operatorPassword":"disposable-password"}`, 400)
	edit("ignored", addr, prefix+oper+`],"saveOperator":true,"operatorPassword":"disposable-password\r\nQUIT"}`, 400)
	edit("ignored", addr, prefix+`{"text":"/msg Gate ${secret:key}"}],"secrets":{"key":"`+strings.Repeat("x", 505)+`"}}`, 400)
	if len(read().Rows) > 0 {
		t.Fatal("invalid rows survived")
	}
	change := prefix + `{"text":"/mode +R"},{"text":"/msg Gate login ${secret:key}"},{"text":"/msg Gate disposable-hidden"},` + oper + `,{"text":"/sajoin #only"}],"saveOperator":true,"operatorPassword":"disposable-password","secrets":{"key":"disposable-key"}}`
	edit("reader", addr, change, 200)
	saved := read()
	if saved.Revision == "" || !saved.Enabled || len(saved.Rows) != 5 || saved.Rows[1].Template != "/msg Gate login ${secret:key}" || saved.Rows[2].State != "saved" || saved.Operator != "saved" {
		t.Fatal("saved list lost its order or credential states")
	}
	edit("ignored", addr, change, 400)
	edit("reader", addr, "", 200)
	edit("ignored", "127.0.0.1:1", "", 400)
	keep := `,"onConnect":{"revision":"` + saved.Revision + `","enabled":false,"rows":[{"id":"` + saved.Rows[2].ID + `"},{"id":"` + saved.Rows[3].ID + `"}]}`
	edit("ignored", "127.0.0.1:1", keep, 400)
	edit("reader", addr, keep, 200)
	disabled := read()
	if disabled.Enabled || disabled.Operator != "none" || disabled.Revision == saved.Revision || disabled.Rows[0].State != "saved" {
		t.Fatal("disabling lost the saved message or kept a removed password")
	}
	edit("ignored", addr, keep, 400)
	edit("reader", addr, `,"onConnect":{"revision":"`+disabled.Revision+`","rows":[]}`, 200)
	if len(read().Rows) != 0 {
		t.Fatal("deleted rows returned")
	}
}
