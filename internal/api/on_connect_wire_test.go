package api

import (
	"bytes"
	"encoding/json/v2"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestOnConnectWaitsForThisConnectionsOperatorReply(t *testing.T) {
	var logs bytes.Buffer
	t.Cleanup(func() {
		if strings.Contains(logs.String(), "disposable-") {
			t.Error("credential in server logs")
		}
	})
	wire := make(chan string, 64)
	r := startRigOn(t, Config{}, simnet.Options{Operators: map[string]string{"alex": "disposable-password"}, Received: func(line string) {
		if strings.HasPrefix(line, "@") {
			_, line, _ = strings.Cut(line, " ")
		}
		command, params, _ := strings.Cut(line, " ")
		result := command
		switch command {
		case "PRIVMSG":
			if params == "Gate :login  disposable-key  " {
				result = "bot"
			}
		case "MODE", "SAJOIN":
			result = line
		case "OPER":
			if params == "alex disposable-password" {
				result = "operator"
			}
		default:
			return
		}
		select {
		case wire <- result:
		case <-t.Context().Done():
		}
	}}, zerolog.New(zerolog.SyncWriter(&logs)))
	r.joinLounge(t)
	r.irc.Join("Gate", "#lounge")
	server := httptest.NewServer(r.handler)
	client := newBrowser(t, server, "")
	r.irc.HoldAnswers()
	a := client.call("PUT", "/api/networks/1", `{"nick":"worker","address":"`+r.irc.Addr()+`","onConnect":{"enabled":true,"saveOperator":true,"operatorPassword":"disposable-password","secrets":{"key":"disposable-key"},"rows":[{"text":"/mode +R"},{"text":"/msg Gate login  ${secret:key}  "},{"text":"/oper alex ${secret:oper_password}"},{"text":"/sajoin #only"},{"text":"/sajoin worker #second"}]}}`)
	server.Close()
	if a.status != 200 {
		t.Fatalf("save returned %d", a.status)
	}
	want := func(expected ...string) {
		t.Helper()
		for _, next := range expected {
			select {
			case got := <-wire:
				if got != next {
					t.Fatalf("got %s, expected %s", got, next)
				}
			case <-time.After(waitLimit):
				t.Fatalf("missing %s", next)
			}
		}
	}
	want("MODE worker +R", "bot", "operator")
	r.irc.DropConnections()
	want("MODE worker +R", "bot", "operator")
	r.irc.ReleaseAnswers()
	want("SAJOIN #only", "SAJOIN worker #second")
	ctx := t.Context()
	settings, err := r.chat.NetworkSettings(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, watching, err := r.chat.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer watching.Close()
	change := &bouncer.ConnectEdit{Enabled: true, SaveOperator: true, Revision: settings.OnConnect.Revision, OperatorPassword: new("disposable-wrong")}
	for _, row := range settings.OnConnect.Rows {
		change.Rows = append(change.Rows, bouncer.ConnectRowEdit{ID: row.ID})
	}
	if _, err := r.chat.EditNetwork(ctx, 1, bouncer.NetworkEdit{Address: r.irc.Addr(), Nick: "retry", OnConnect: change}); err != nil {
		t.Fatal(err)
	}
	want("MODE retry +R", "bot", "OPER")
	waitForLine(t, watching, "On connect step 3. IRC operator sign-in failed.")
	waitForLine(t, watching, "On connect step 5. Skipped /sajoin. IRC operator status is required.")
	for _, buffer := range snapshot.Buffers {
		if buffer.Name == "#lounge" {
			if _, err := r.chat.Send(ctx, bouncer.SendRequest{Buffer: buffer.ID, Text: "ordinary chat", ClientTag: "after-refusal"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	want("PRIVMSG")
	saved, err := r.chat.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(saved)
	if err != nil || bytes.Contains(data, []byte("disposable-")) {
		t.Fatal("unsafe client snapshot")
	}
	for _, buffer := range saved.Buffers {
		page, err := r.reader.Page(ctx, buffer.ID, history.Latest(), 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range page.Messages {
			if strings.Contains(line.Text, "disposable-") {
				t.Fatal("credential in history")
			}
		}
	}
}
