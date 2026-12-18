package api

import (
	"bytes"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestOperatorSignInOnlyReachesTheConfirmedConnection(t *testing.T) {
	const marker = "operator-fixture-only"
	const password = " :" + marker + " pass "
	var logs bytes.Buffer
	checkPrivate := func(where, contents string) {
		t.Helper()
		if strings.Contains(contents, marker) {
			t.Errorf("operator password in %s", where)
		}
	}
	t.Cleanup(func() { checkPrivate("logs", logs.String()) })

	lines := make(chan string, 16)
	network := func(id string) simnet.Options {
		return simnet.Options{
			Operators: map[string]string{"simop": password},
			Received: func(line string) {
				if strings.HasPrefix(line, "OPER ") || strings.Contains(line, marker) || line == "VERSION" {
					select {
					case lines <- id + " " + line:
					case <-t.Context().Done():
					}
				}
			},
		}
	}
	expectLine := func(want string) {
		t.Helper()
		select {
		case received := <-lines:
			if received != want {
				t.Fatal("unexpected line or connection")
			}
		case <-time.After(waitLimit):
			t.Fatal("the simulator did not receive the expected line")
		}
	}
	ctx := t.Context()
	started := startRigOn(t, Config{}, network("first"), zerolog.New(zerolog.SyncWriter(&logs)))
	started.joinLounge(t)
	snapshot, watcher, err := started.chat.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	first := snapshot.Networks[0]
	if first.Operator || first.Connection == "" {
		t.Fatal("expected a fresh non-operator connection")
	}
	wait := func(id domain.NetworkID, phase domain.NetworkPhase, operator bool) domain.NetworkStatus {
		t.Helper()
		deadline := time.After(waitLimit)
		for {
			select {
			case event := <-watcher.Events():
				if changed, ok := event.(domain.NetworkChanged); ok && changed.Status.ID == id &&
					changed.Status.Phase == phase && changed.Status.Operator == operator {
					return changed.Status
				}
			case <-deadline:
				t.Fatalf("no %s status with operator=%v", phase, operator)
			}
		}
	}
	other, err := simnet.Listen(ctx, "127.0.0.1:0", network("second"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := started.chat.AddNetwork(ctx, domain.NetworkConfig{Name: "other", Address: other.Addr(), Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	wait(second.ID, domain.PhaseReady, false)
	request := func(id domain.NetworkID, connection, name, pass string) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]string{"connection": connection, "name": name, "password": pass})
		if err != nil {
			t.Error("could not encode fixture")
		}
		path := "/api/networks/" + strconv.FormatInt(int64(id), 10) + "/operator"
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		started.handler.ServeHTTP(w, r)
		return w
	}
	expect := func(response *httptest.ResponseRecorder, status int) {
		t.Helper()
		checkPrivate("HTTP response", response.Body.String())
		if response.Code != status {
			t.Fatalf("operator sign-in returned %d, want %d", response.Code, status)
		}
	}
	expect(request(second.ID, first.Connection, "simop", password), http.StatusServiceUnavailable)
	expect(request(first.ID, "", "simop", password), http.StatusServiceUnavailable)
	for _, name := range []string{"", "a b", "a\u0085b", ":invalid", "a\x00b", "a\r\nb"} {
		expect(request(first.ID, first.Connection, name, password), http.StatusBadRequest)
	}
	for _, pass := range []string{"", marker + "\nQUIT", marker + "\r", marker + "\x00", marker + strings.Repeat("ø", 256)} {
		expect(request(first.ID, first.Connection, "simop", pass), http.StatusBadRequest)
	}
	expect(request(first.ID, first.Connection, "simop", marker), http.StatusConflict)
	expectLine("first OPER simop " + marker)
	started.irc.HoldAnswers()
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		select {
		case result <- request(first.ID, first.Connection, "simop", password):
		case <-ctx.Done():
		}
	}()
	expectLine("first OPER simop :" + password)
	expect(request(first.ID, first.Connection, "simop", marker), http.StatusTooManyRequests)
	if pending, err := started.chat.Snapshot(ctx); err != nil || pending.Networks[0].Operator || pending.Networks[1].Operator {
		t.Fatal("sending credentials must not grant privileges")
	}
	select {
	case <-result:
		t.Fatal("operator sign-in returned before a reply")
	default:
	}
	started.irc.ReleaseAnswers()
	select {
	case response := <-result:
		expect(response, http.StatusNoContent)
	case <-time.After(waitLimit):
		t.Fatal("operator sign-in did not finish")
	}
	if confirmed := wait(first.ID, domain.PhaseReady, true); confirmed.Connection != first.Connection {
		t.Fatal("confirmation moved to another connection")
	}
	settings, err := started.chat.NetworkSettings(ctx, first.ID)
	if err != nil || settings.OnConnect.SaveOperator || settings.OnConnect.Operator != domain.SecretNone || len(settings.OnConnect.Rows) != 0 {
		t.Fatal("manual sign-in changed the saved automation")
	}
	send := func(text string) {
		t.Helper()
		if _, err := started.chat.Send(ctx, bouncer.SendRequest{Buffer: snapshot.Buffers[0].ID, Text: text, ClientTag: text}); err != nil {
			t.Fatal(err)
		}
	}
	send("/quote MODE reader -o")
	wait(first.ID, domain.PhaseReady, false)
	expect(request(first.ID, first.Connection, "simop", password), http.StatusNoContent)
	expectLine("first OPER simop :" + password)
	wait(first.ID, domain.PhaseReady, true)
	started.irc.DropConnections()
	if lost := wait(first.ID, domain.PhaseWaiting, false); lost.Connection != "" {
		t.Fatal("disconnected status kept the previous connection")
	}
	current := wait(first.ID, domain.PhaseReady, false)
	if current.Connection == first.Connection || current.Connection == "" {
		t.Fatal("new connection reused a sign-in prompt")
	}
	expect(request(first.ID, first.Connection, "simop", password), http.StatusServiceUnavailable)
	send("/version")
	expectLine("first VERSION")

	saved, err := started.chat.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range saved.Networks {
		if n.Operator {
			t.Fatal("operator status survived reconnect or moved to another network")
		}
	}
	data, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	checkPrivate("snapshot", string(data))
	for _, buffer := range saved.Buffers {
		page, err := started.reader.Page(ctx, buffer.ID, history.Latest(), 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range page.Messages {
			checkPrivate("saved message", line.Text)
		}
	}
}
