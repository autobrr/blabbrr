package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/bouncer"
)

func TestAutobrrWarnsBeforeRevokingTheCurrentGrant(t *testing.T) {
	for _, action := range []string{"save", "leave"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			r := startRig(t, Config{})
			r.joinLounge(t)
			server := httptest.NewServer(r.handler)
			t.Cleanup(server.Close)
			client := newBrowser(t, server, "")
			grant := func() string {
				t.Helper()
				password, err := bouncer.IssueAutobrrGrant(ctx, r.store, "simnet", []string{"#lounge"})
				if err != nil {
					t.Fatal(err)
				}
				return password
			}
			password := grant()
			room, err := r.reader.BufferNamed(ctx, 1, "#lounge")
			if err != nil {
				t.Fatal(err)
			}
			call := func(confirm string, want int) string {
				t.Helper()
				method, path := "PUT", "/api/networks/1"
				body := map[string]string{"address": r.irc.Addr(), "nick": "reader", "account": "other", "accountPassword": "disposable-account"}
				if action == "leave" {
					method, path = "POST", fmt.Sprintf("/api/buffers/%d/messages", room.ID)
					body = map[string]string{"text": "/part", "clientTag": "leave"}
				}
				if confirm != "" {
					body["confirmAutobrr"] = confirm
				}
				data, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				a := client.call(method, path, string(data))
				verifier := sha256.Sum256([]byte(password))
				if a.status != want || strings.Contains(a.body, password) || strings.Contains(a.body, "disposable-") || strings.Contains(a.body, hex.EncodeToString(verifier[:])) || strings.Contains(a.body, "verifier") {
					t.Fatalf("status %d, want %d with no credentials", a.status, want)
				}
				active, err := r.store.AutobrrActive(ctx, verifier)
				if err != nil || active != (want == 409) {
					t.Fatalf("grant active = %v after %d (%v)", active, want, err)
				}
				if want == 200 {
					return ""
				}
				var reply struct {
					Code     string `json:"code"`
					Revision string `json:"revision"`
					Network  string `json:"network"`
				}
				if json.Unmarshal([]byte(a.body), &reply) != nil || reply.Code != "autobrr_revoke" || reply.Network != "simnet" || reply.Revision == "" {
					t.Fatal("no warning identifying the current grant")
				}
				settings, err := r.chat.NetworkSettings(ctx, 1)
				if err != nil || settings.Account != "" || settings.HasAccountPassword || !slices.Contains(r.irc.Members("#lounge"), "reader") {
					t.Fatal("the edit or PART took effect before confirmation")
				}
				return reply.Revision
			}
			first := call("", 409)
			password = grant()
			second := call(first, 409)
			if second == first {
				t.Fatal("a replacement grant reused a confirmation")
			}
			call(second, 200)
		})
	}
}
