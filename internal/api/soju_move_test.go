package api

import (
	"encoding/json/v2"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAMoveOffSojuIsPlannedStartedAndFollowedWithoutASecretComingBack(t *testing.T) {
	r := startRigOn(t, Config{}, simnet.Options{}, zerolog.Nop())
	host, port, err := net.SplitHostPort(r.irc.Addr())
	if err != nil {
		t.Fatal(err)
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	soju, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{
		Accounts: map[string]string{"silt": "hunter2"},
		Upstreams: []simnet.Upstream{{
			Name: "Harbor", Host: host, Port: number, Nick: "silt", State: "connected", Archive: &simnet.Archive{},
			Channels: []string{"#lounge [joined]"}, Modes: map[string]string{"#lounge": "+k sesame"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(r.handler)
	t.Cleanup(server.Close)
	client := newBrowser(t, server, "")
	var bodies strings.Builder
	post := func(path, body string, status int) string {
		t.Helper()
		got := client.call(http.MethodPost, path, body)
		if got.status != status {
			t.Fatalf("%s answered %d %s, want %d", path, got.status, got.body, status)
		}
		bodies.WriteString(got.body)
		return got.body
	}

	stream := openStream(t, server, "")
	var imported struct {
		Networks []struct {
			ID domain.NetworkID `json:"id"`
		} `json:"networks"`
	}
	added := post("/api/soju/imports", `{"address":"`+soju.Addr()+`","username":"silt","password":"hunter2","names":["Harbor"]}`, http.StatusCreated)
	if err := json.Unmarshal([]byte(added), &imported); err != nil || len(imported.Networks) != 1 {
		t.Fatalf("importing answered %s: %v", added, err)
	}
	network := imported.Networks[0].ID
	for ready := false; !ready; {
		var status domain.NetworkStatus
		if err := json.Unmarshal([]byte(stream.next(t, "network").data), &status); err != nil {
			t.Fatal(err)
		}
		ready = status.ID == network && status.Phase == domain.PhaseReady
	}

	plan := post("/api/soju/moves/plan", fmt.Sprintf(`{"network":%d}`, network), http.StatusOK)
	if !strings.Contains(plan, `"address":"`+r.irc.Addr()+`"`) || !strings.Contains(plan, `"key":"known"`) {
		t.Errorf("the plan is %s", plan)
	}
	request := fmt.Sprintf(`{"network":%d,"address":%q,"nick":"silt","serverPassword":"fresh-pass","channels":[{"name":"#lounge"}]`, network, r.irc.Addr())
	if refused := post("/api/soju/moves", request+`,"inviteCommands":["Bot invite USERNAME fresh-key"]}`, http.StatusBadRequest); !strings.Contains(refused, "placeholders") {
		t.Errorf("an unfilled invite command answered %s", refused)
	}
	r.irc.Hold("silt")
	if started := post("/api/soju/moves", request+"}", http.StatusAccepted); !strings.Contains(started, `"state":"waiting"`) {
		t.Errorf("starting answered %s", started)
	}
	for state := domain.SojuMoveState(""); state != domain.MoveConnecting; {
		event := stream.next(t, "soju-move").data
		bodies.WriteString(event)
		var move domain.SojuMove
		if err := json.Unmarshal([]byte(event), &move); err != nil || move.Network != network || !move.State.Active() {
			t.Fatalf("the move went to %s: %v", event, err)
		}
		state = move.State
	}
	room, err := r.reader.BufferNamed(t.Context(), network, "*")
	if err != nil {
		t.Fatal(err)
	}
	if held := post(fmt.Sprintf("/api/buffers/%d/messages", room.ID), `{"text":"/join #other","clientTag":"one"}`, http.StatusServiceUnavailable); !strings.Contains(held, `"code":"moving"`) {
		t.Errorf("a join during the move answered %s", held)
	}
	snapshot := openStream(t, server, "").next(t, "snapshot").data
	bodies.WriteString(snapshot)
	if !strings.Contains(snapshot, fmt.Sprintf(`"sojuMoves":[{"network":%d,"state":"connecting"`, network)) {
		t.Errorf("the snapshot leaves the move out: %s", snapshot)
	}
	for _, secret := range []string{"hunter2", "sesame", "fresh-pass", "fresh-key"} {
		if strings.Contains(bodies.String(), secret) {
			t.Errorf("an answer tells %q", secret)
		}
	}
}

func TestEverySojuNetworkIsPreviewedAndMovedInOneRequestWithoutASecretComingBack(t *testing.T) {
	r := startRigOn(t, Config{}, simnet.Options{}, zerolog.Nop())
	host, port, err := net.SplitHostPort(r.irc.Addr())
	if err != nil {
		t.Fatal(err)
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	soju, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{
		Accounts: map[string]string{"silt": "hunter2"},
		Upstreams: []simnet.Upstream{{
			Name: "Harbor", Host: host, Port: number, Nick: "silt", State: "connected", Archive: &simnet.Archive{},
			Channels: []string{"#lounge [joined]"}, Modes: map[string]string{"#lounge": "+k sesame"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(r.handler)
	t.Cleanup(server.Close)
	client := newBrowser(t, server, "")
	login := `"address":"` + soju.Addr() + `","username":"silt","password":"hunter2"`
	preview := client.call(http.MethodPost, "/api/soju/preview", "{"+login+"}")
	for _, part := range []string{`"soju":"1"`, `"network":0`, `"address":"` + r.irc.Addr() + `"`, `"history":"available"`, `"key":"known"`, `"complete":true`} {
		if preview.status != http.StatusOK || !strings.Contains(preview.body, part) {
			t.Errorf("the preview answered %d %s without %s", preview.status, preview.body, part)
		}
	}
	setup := func(address, invite string, status int) string {
		t.Helper()
		answer := client.call(http.MethodPost, "/api/soju/setup", fmt.Sprintf(`{%s,"networks":[{"soju":"1","network":0,"address":%q,"nick":"silt","account":"silt","accountPassword":"fresh-pass","inviteCommands":[%q],"oldMessages":true,"channels":[{"name":"#lounge"}]}]}`, login, address, invite))
		if answer.status != status {
			t.Fatalf("the setup answered %d %s, want %d", answer.status, answer.body, status)
		}
		return answer.body
	}
	if refused := setup(r.irc.Addr(), "Bot invite USERNAME fresh-key", http.StatusBadRequest); !strings.Contains(refused, "placeholders") {
		t.Errorf("an unfilled invite command answered %s", refused)
	}
	if refused := setup("", "", http.StatusBadRequest); !strings.Contains(refused, "Harbor: enter the IRC server and port") {
		t.Errorf("a missing address answered %s", refused)
	}
	started := setup(r.irc.Addr(), "Bot invite fresh-key", http.StatusAccepted)
	if !strings.Contains(started, `"moves":[{"network":1,"state":"waiting"`) {
		t.Errorf("the setup answered %s", started)
	}
	snapshot := openStream(t, server, "").next(t, "snapshot").data
	for _, secret := range []string{"hunter2", "sesame", "fresh-pass", "fresh-key"} {
		if strings.Contains(preview.body+started+snapshot, secret) {
			t.Errorf("an answer tells %q", secret)
		}
	}
}

func TestAnOldSojuIsRefusedWithTheSameReasonOnEachSetupRoute(t *testing.T) {
	r := startRigOn(t, Config{}, simnet.Options{}, zerolog.Nop())
	soju, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{
		Accounts: map[string]string{"silt": "hunter2"}, Outdated: true,
		Upstreams: []simnet.Upstream{{Name: "Harbor", Host: "irc.harbor.test", Port: 6667, Nick: "silt", State: "connected", Archive: &simnet.Archive{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(r.handler)
	t.Cleanup(server.Close)
	client := newBrowser(t, server, "")
	login := fmt.Sprintf(`{"address":%q,"username":"silt","password":"hunter2"`, soju.Addr())
	direct := fmt.Sprintf(`"network":0,"address":%q,"nick":"silt"`, r.irc.Addr())
	for _, ask := range []struct{ path, body string }{
		{"/api/soju/networks", login + `}`},
		{"/api/soju/preview", login + `}`},
		{"/api/soju/imports", login + `,"names":["Harbor"]}`},
		{"/api/soju/imports", login + `,"names":["Harbor"],"history":false}`},
		{"/api/soju/imports", login + `,"names":["Harbor"],"history":true}`},
		{"/api/soju/review", login + `,"id":"1","name":"Harbor"}`},
		{"/api/soju/setup", login + `,"networks":[{"soju":"1",` + direct + `}]}`},
	} {
		if got := client.call(http.MethodPost, ask.path, ask.body); got.status != http.StatusBadRequest || !strings.Contains(got.body, `"error":"Upgrade soju to 0.6.0 or newer before importing or moving networks. Existing connections will keep working."`) {
			t.Errorf("%s answered %d %s", ask.path, got.status, got.body)
		}
	}
}
