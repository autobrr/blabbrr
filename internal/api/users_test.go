package api

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/push"
	"github.com/s0up4200/blabbrr/internal/simnet"
	"github.com/s0up4200/blabbrr/internal/tenant"
)

// twoUsers runs the server the way main does: one control store and a
// registry that opens each user's own tenant under data/users/.
type twoUsers struct {
	data     string
	server   *httptest.Server
	accounts *auth.Accounts
	registry *tenant.Registry
	ada      browser
	bryn     browser
	adaID    string
	brynID   string
}

func startTwoUsers(t *testing.T) twoUsers {
	t.Helper()
	ctx := t.Context()
	data := t.TempDir()
	controlStore, err := control.OpenSQLite(ctx, filepath.Join(data, control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := controlStore.Close(); err != nil {
			t.Error(err)
		}
	})
	var registry *tenant.Registry
	accounts := auth.New(controlStore, auth.Options{
		SessionEnded:    func(ctx context.Context, ended control.EndedSession) { registry.SessionEnded(ctx, ended) },
		PasswordChanged: func(ctx context.Context, user string) error { return registry.PasswordChanged(ctx, user) },
	})
	config := tenant.Config{
		Log:         zerolog.Nop(),
		Bouncer:     bouncer.Options{Timing: fastTiming},
		Push:        push.Options{Hold: 50 * time.Millisecond},
		UploadLimit: uploadLimit,
		Session:     accounts.SessionOf,
	}
	registry = tenant.NewRegistry(ctx, data, config.Open, zerolog.Nop())
	t.Cleanup(func() {
		if err := registry.Shutdown(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	parts := Parts{
		Tenants: registry, Accounts: accounts, Logins: controlStore.Logins(), ExternalUploads: true,
		UploadLimit: uploadLimit, Web: fstest.MapFS{"index.html": {Data: []byte("chat")}}, Log: zerolog.Nop(),
	}
	server := httptest.NewServer(New(parts, Config{}))
	t.Cleanup(server.Close)
	users := twoUsers{data: data, server: server, accounts: accounts, registry: registry, ada: newBrowser(t, server, "/"), bryn: newBrowser(t, server, "/")}
	users.ada.expect("ada sets up the server", http.MethodPost, "api/auth/setup", `{"username":"ada","password":"ada's password"}`, http.StatusCreated)
	if _, err := accounts.AddUser(ctx, auth.Credentials{Username: "bryn", Password: "bryn's password"}, control.Member); err != nil {
		t.Fatal(err)
	}
	users.bryn.expect("bryn signs in", http.MethodPost, "api/auth/login", `{"username":"bryn","password":"bryn's password"}`, http.StatusOK)
	for name, id := range map[string]*string{"ada": &users.adaID, "bryn": &users.brynID} {
		user, err := accounts.Find(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		*id = user.ID
	}
	return users
}

func (u twoUsers) tenant(t *testing.T, id string) *tenant.Runtime {
	t.Helper()
	runtime, ok := u.registry.Get(id)
	if !ok {
		t.Fatalf("user %s has no running tenant", id)
	}
	return runtime
}

func joinNetwork(t *testing.T, chat *bouncer.Bouncer, irc *simnet.Server, nick string) {
	t.Helper()
	ctx := t.Context()
	_, watching, err := chat.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer watching.Close()
	if _, err := chat.AddNetwork(ctx, domain.NetworkConfig{Name: "simnet", Address: irc.Addr(), Nick: nick, Channels: []domain.ChannelConfig{{Name: "#lounge"}}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for {
		select {
		case event := <-watching.Events():
			if changed, ok := event.(domain.NetworkChanged); ok && changed.Status.Phase == domain.PhaseReady {
				return
			}
		case <-deadline.C:
			t.Fatal("the network never became ready")
		}
	}
}

// quiet fails if the stream carries a message event within a short while.
func (s stream) quiet(t *testing.T, why string) {
	t.Helper()
	wait := time.NewTimer(300 * time.Millisecond)
	defer wait.Stop()
	for {
		select {
		case event, ok := <-s.events:
			if ok && event.kind == "message" {
				t.Fatalf("%s: the stream carried %s", why, event.data)
			}
		case <-wait.C:
			return
		}
	}
}

func TestEachUserSeesOnlyTheirOwnChatSearchAndUploads(t *testing.T) {
	ctx := t.Context()
	users := startTwoUsers(t)
	irc, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	if me := users.ada.expect("ada asks who she is", http.MethodGet, "api/auth/me", "", http.StatusOK); !strings.Contains(me, `"role":"admin"`) {
		t.Fatalf("ada's me said %s, want the admin role", me)
	}
	if me := users.bryn.expect("bryn asks who she is", http.MethodGet, "api/auth/me", "", http.StatusOK); !strings.Contains(me, `"role":"user"`) {
		t.Fatalf("bryn's me said %s, want the user role", me)
	}
	joinNetwork(t, users.tenant(t, users.adaID).Chat, irc, "ada")
	irc.Join("zeph", "#lounge")

	adaEvents := streamWith(t, &http.Client{Jar: users.ada.client.Jar}, users.server.URL+"/api/events")
	brynEvents := streamWith(t, &http.Client{Jar: users.bryn.client.Jar}, users.server.URL+"/api/events")
	if snapshot := adaEvents.next(t, "snapshot"); !strings.Contains(snapshot.data, "simnet") {
		t.Fatalf("ada's snapshot lacks her network: %s", snapshot.data)
	}
	if snapshot := brynEvents.next(t, "snapshot"); strings.Contains(snapshot.data, "simnet") || strings.Contains(snapshot.data, "#lounge") {
		t.Fatalf("bryn's snapshot shows ada's network: %s", snapshot.data)
	}
	irc.Say("zeph", "#lounge", "for ada only")
	var line domain.Message
	for line.Text != "for ada only" {
		if err := json.Unmarshal([]byte(adaEvents.next(t, "message").data), &line); err != nil {
			t.Fatal(err)
		}
	}
	brynEvents.quiet(t, "ada's line reached bryn")
	room := "api/buffers/" + strconv.FormatInt(int64(line.Buffer), 10) + "/messages"
	if read := users.ada.expect("ada reads her room", http.MethodGet, room, "", http.StatusOK); !strings.Contains(read, "for ada only") {
		t.Fatalf("ada's room lacks her line: %s", read)
	}
	if got := users.bryn.call(http.MethodGet, room, ""); strings.Contains(got.body, "for ada only") {
		t.Fatalf("bryn read ada's room: %d %s", got.status, got.body)
	}
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	retry := time.NewTicker(20 * time.Millisecond)
	defer retry.Stop()
	for !strings.Contains(users.ada.expect("ada searches", http.MethodGet, "api/search?q=ada", "", http.StatusOK), "for ada only") {
		select {
		case <-deadline.C:
			t.Fatal("ada's search never found her line")
		case <-retry.C:
		}
	}
	if found := users.bryn.expect("bryn searches", http.MethodGet, "api/search?q=ada", "", http.StatusOK); strings.Contains(found, "for ada only") {
		t.Fatalf("bryn's search found ada's line: %s", found)
	}

	link := users.ada.expect("ada uploads", http.MethodPost, "api/uploads?name=notes.txt", "ada's notes", http.StatusCreated)
	var saved uploaded
	if err := json.Unmarshal([]byte(link), &saved); err != nil {
		t.Fatal(err)
	}
	stranger := newBrowser(t, users.server, "/")
	if got := stranger.call(http.MethodGet, saved.URL, ""); got.status != http.StatusOK || got.body != "ada's notes" {
		t.Fatalf("the public link answered %d %q, want ada's file", got.status, got.body)
	}
	for user, want := range map[string]int{users.adaID: 1, users.brynID: 0} {
		// The temporary folder may hold glob characters, so read it literally.
		uploads := filepath.Join(tenant.Dir(users.data, user), "uploads")
		tokens, err := os.ReadDir(uploads)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		var found []string
		for _, token := range tokens {
			if _, err := os.Lstat(filepath.Join(uploads, token.Name(), "notes.txt")); err == nil {
				found = append(found, token.Name())
			}
		}
		if len(found) != want {
			t.Errorf("user %s holds uploads %v, want %d", user, found, want)
		}
	}
}

func TestEndingOneUsersSignInOrPasswordLeavesTheOtherUserAlone(t *testing.T) {
	ctx := t.Context()
	users := startTwoUsers(t)
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) }))
	t.Cleanup(service.Close)
	const keys = `"keys":{"p256dh":"BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM","auth":"AAAAAAAAAAAAAAAAAAAAAA"}`
	grants := map[string]string{}
	for name, device := range map[string]browser{"ada": users.ada, "bryn": users.bryn} {
		device.expect(name+" registers for alerts", http.MethodPut, "api/push/devices", `{"endpoint":"`+service.URL+`/`+name+`",`+keys+`}`, http.StatusNoContent)
		id := map[string]string{"ada": users.adaID, "bryn": users.brynID}[name]
		runtime := users.tenant(t, id)
		if _, err := runtime.Chat.AddNetwork(ctx, domain.NetworkConfig{Name: "local", Address: "127.0.0.1:1", Nick: name, Disabled: true, Channels: []domain.ChannelConfig{{Name: "#a"}}}); err != nil {
			t.Fatal(err)
		}
		grant, err := bouncer.IssueAutobrrGrant(ctx, runtime.Store, "local", []string{"#a"})
		if err != nil {
			t.Fatal(err)
		}
		grants[id] = grant
	}
	endpoints := func(user string) []string {
		t.Helper()
		devices, err := users.tenant(t, user).Store.PushDevices(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, device := range devices {
			got = append(got, strings.TrimPrefix(device.Endpoint, service.URL))
		}
		slices.Sort(got)
		return got
	}
	if ada, bryn := endpoints(users.adaID), endpoints(users.brynID); !slices.Equal(ada, []string{"/ada"}) || !slices.Equal(bryn, []string{"/bryn"}) {
		t.Fatalf("ada's tenant holds %v and bryn's %v, want each user's own device only", ada, bryn)
	}

	users.bryn.expect("bryn changes her password", http.MethodPut, "api/auth/password", `{"currentPassword":"bryn's password","newPassword":"bryn's new password"}`, http.StatusOK)
	for user, want := range map[string]bool{users.adaID: true, users.brynID: false} {
		active, err := users.tenant(t, user).Store.AutobrrActive(ctx, sha256.Sum256([]byte(grants[user])))
		if err != nil || active != want {
			t.Errorf("user %s's autobrr grant after bryn's password change: active=%v %v, want %v", user, active, err, want)
		}
	}
	if bryn := endpoints(users.brynID); !slices.Equal(bryn, []string{"/bryn"}) {
		t.Fatalf("bryn's device after changing the password on it: %v, want it kept", bryn)
	}

	users.ada.expect("ada signs out", http.MethodPost, "api/auth/logout", "", http.StatusNoContent)
	if ada, bryn := endpoints(users.adaID), endpoints(users.brynID); len(ada) != 0 || !slices.Equal(bryn, []string{"/bryn"}) {
		t.Fatalf("after ada signed out her tenant holds %v and bryn's %v, want only bryn's device", ada, bryn)
	}
	users.ada.expect("ada after signing out", http.MethodGet, "api/auth/me", "", http.StatusUnauthorized)
	users.bryn.expect("bryn after ada signed out", http.MethodGet, "api/auth/me", "", http.StatusOK)
}

func TestAnUnreadableUploadsFolderDoesNotHideAnotherUsersFile(t *testing.T) {
	users := startTwoUsers(t)
	// Tenants are searched in id order, so the file belongs to the later one.
	owner, otherID := users.bryn, users.adaID
	if users.adaID > users.brynID {
		owner, otherID = users.ada, users.brynID
	}
	link := owner.expect("the later user uploads", http.MethodPost, "api/uploads?name=notes.txt", "my notes", http.StatusCreated)
	var saved uploaded
	if err := json.Unmarshal([]byte(link), &saved); err != nil {
		t.Fatal(err)
	}
	token, _, _ := strings.Cut(strings.TrimPrefix(saved.URL, "uploads/"), "/")
	broken := filepath.Join(tenant.Dir(users.data, otherID), "uploads", token)
	if err := os.MkdirAll(filepath.Dir(broken), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	stranger := newBrowser(t, users.server, "/")
	if got := stranger.call(http.MethodGet, saved.URL, ""); got.status != http.StatusOK || got.body != "my notes" {
		t.Fatalf("the link answered %d %q while the other user's folder failed, want the file", got.status, got.body)
	}
}

func TestSigningInAgainDropsTheDevicesOfTheEndedSignIn(t *testing.T) {
	ctx := t.Context()
	users := startTwoUsers(t)
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) }))
	t.Cleanup(service.Close)
	const keys = `"keys":{"p256dh":"BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM","auth":"AAAAAAAAAAAAAAAAAAAAAA"}`
	users.ada.expect("ada registers for alerts", http.MethodPut, "api/push/devices", `{"endpoint":"`+service.URL+`/ada",`+keys+`}`, http.StatusNoContent)
	users.ada.expect("ada signs in again", http.MethodPost, "api/auth/login", `{"username":"ada","password":"ada's password"}`, http.StatusOK)
	devices, err := users.tenant(t, users.adaID).Store.PushDevices(ctx)
	if err != nil || len(devices) != 0 {
		t.Fatalf("after signing in again ada's tenant holds %+v %v, want the ended sign-in's device gone", devices, err)
	}
	users.ada.expect("ada after signing in again", http.MethodGet, "api/auth/me", "", http.StatusOK)
}
