package quassel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func importFixture(t *testing.T, database, extra string) Report {
	t.Helper()
	source, err := backlog.OpenQuasselAccount(t.Context(), backlogtest.SQLite(t, backlogtest.QuasselAccount(false)+extra), "soup")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Import(t.Context(), Request{Source: source, Database: database, CheckSpace: func(history.ImportSpace) error { return nil }})
	if err := errors.Join(err, source.Close()); err != nil {
		t.Fatal(err)
	}
	return report
}

type imported struct {
	t        *testing.T
	reader   *history.Reader
	networks []domain.Network
	buffers  []domain.Buffer
}

func open(t *testing.T, database string) imported {
	t.Helper()
	ctx := t.Context()
	store, err := history.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	networks, err := store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	buffers, err := store.Reader().Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return imported{t: t, reader: store.Reader(), networks: networks, buffers: buffers}
}

func (i imported) network(name string) domain.Network {
	i.t.Helper()
	index := slices.IndexFunc(i.networks, func(network domain.Network) bool { return network.Config.Name == name })
	if index < 0 {
		i.t.Fatalf("no network %q", name)
	}
	return i.networks[index]
}

func (i imported) buffer(network, name string) domain.Buffer {
	i.t.Helper()
	id := i.network(network).ID
	index := slices.IndexFunc(i.buffers, func(buffer domain.Buffer) bool { return buffer.Network == id && buffer.Name == name })
	if index < 0 {
		i.t.Fatalf("no buffer %q on %s", name, network)
	}
	return i.buffers[index]
}

func (i imported) lines(network, name string) []string {
	i.t.Helper()
	page, err := i.reader.Page(i.t.Context(), i.buffer(network, name).ID, history.Latest(), 100)
	if err != nil {
		i.t.Fatal(err)
	}
	lines := make([]string, 0, len(page.Messages))
	for _, message := range page.Messages {
		lines = append(lines, fmt.Sprintf("%s <%s> %s", message.Kind, message.Nick, message.Text))
	}
	return lines
}

func TestImportCopiesNetworksChannelsAndHistory(t *testing.T) {
	database := filepath.Join(t.TempDir(), "blabbrr.db")
	report := importFixture(t, database, "")
	if report.User != "soup" || report.Imported() != 2 || report.Lines != 9 || report.Unsupported != 2 || report.Networks[2].Skipped == "" {
		t.Fatalf("report = %+v", report)
	}
	for _, file := range []string{database, database + "-wal"} {
		stored, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		for _, secret := range []string{"sasl-secret", "nick-secret", "server-pass", "open-sesame", "door-key", "extra-key", "another account"} {
			if bytes.Contains(stored, []byte(secret)) {
				t.Fatalf("%s holds %q in the clear", filepath.Base(file), secret)
			}
		}
	}

	after := open(t, database)
	libera := after.network("Libera").Config
	if libera.Address != "irc.libera.test:6697" || !libera.TLS || libera.Nick != "soup" || libera.Username != "ladle" || libera.Realname != "Soup Ladle" ||
		libera.Disabled || libera.Account != "soup" || libera.Secrets.AccountPassword != "sasl-secret" {
		t.Fatalf("Libera config = %+v", libera)
	}
	if want := []domain.ChannelConfig{{Name: "#lounge"}, {Name: "#vault"}, {Name: "#extra"}, {Name: "#locked"}}; !slices.Equal(libera.Channels, want) {
		t.Fatalf("Libera channels = %+v, want %+v", libera.Channels, want)
	}
	if keys := libera.Secrets.ChannelKeys; len(keys) != 2 || keys["#vault"] != "open-sesame" || keys["#extra"] != "extra-key" {
		t.Fatalf("Libera channel keys = %v", keys)
	}
	if got, _ := libera.InviteLines(false); !slices.Equal(got, []string{"Gatekeeper !invite soup door-key"}) {
		t.Fatalf("Libera invite commands = %q", got)
	}
	harbor := after.network("Harbor").Config
	if harbor.Address != "irc.harbor.test:7000" || !harbor.Disabled || harbor.Account != "" ||
		harbor.Secrets.AccountPassword != "nick-secret" || harbor.Secrets.ServerPassword != "server-pass" {
		t.Fatalf("Harbor config = %+v secrets = %+v", harbor, harbor.Secrets)
	}

	want := []string{"join <mira> ", "message <mira> evening all", "message <soup> hello mira", "message <mira> soup: ping", "action <mira> waves"}
	if got := after.lines("Libera", "#lounge"); !slices.Equal(got, want) {
		t.Fatalf("#lounge = %q, want %q", got, want)
	}
	if got := after.lines("Libera", domain.ServerBufferName); !slices.Equal(got, []string{"notice <> Welcome"}) {
		t.Fatalf("server buffer = %q", got)
	}
	if old := after.buffer("Libera", "#old"); !old.Closed {
		t.Fatalf("a channel that was left = %+v, want it closed", old)
	}
	if slices.ContainsFunc(after.buffers, func(buffer domain.Buffer) bool { return buffer.Name == "#silent" || buffer.Name == "group" }) {
		t.Fatal("an empty or unsupported conversation was added")
	}
}

func TestImportKeepsReadPositions(t *testing.T) {
	database := filepath.Join(t.TempDir(), "blabbrr.db")
	importFixture(t, database, "INSERT INTO backlog VALUES(13,1711850000500,2,1,0,1,'','late and unread');")
	after := open(t, database)
	if lounge := after.buffer("Libera", "#lounge"); lounge.ReadUpTo != 0 || lounge.Unread == 0 {
		t.Fatalf("#lounge = %+v, want the late line unread", lounge)
	}

	database = filepath.Join(t.TempDir(), "blabbrr.db")
	importFixture(t, database, "")
	after = open(t, database)
	if lounge := after.buffer("Libera", "#lounge"); lounge.Unread != 2 || lounge.Mentions != 1 {
		t.Fatalf("#lounge = %+v, want two unread lines and a mention", lounge)
	}
	for _, name := range []string{"Mira", "#old", "#vault"} {
		if buffer := after.buffer("Libera", name); buffer.Unread != 0 || buffer.ReadUpTo != buffer.Newest {
			t.Fatalf("%s arrives unread: %+v", name, buffer)
		}
	}
}

func TestImportAgainSkipsNetworksThatExist(t *testing.T) {
	database := filepath.Join(t.TempDir(), "blabbrr.db")
	importFixture(t, database, "")
	again := importFixture(t, database, "")
	if again.Imported() != 0 || again.Lines != 0 || again.Networks[0].Skipped != skippedTaken {
		t.Fatalf("second report = %+v", again)
	}
	if after := open(t, database); len(after.networks) != 2 || len(after.lines("Libera", "#lounge")) != 5 {
		t.Fatal("a second import changed the first")
	}
}

func TestImportLeavesNothingWhenItFails(t *testing.T) {
	database := filepath.Join(t.TempDir(), "blabbrr.db")
	source, err := backlog.OpenQuasselAccount(t.Context(), backlogtest.SQLite(t, backlogtest.QuasselAccount(false)), "soup")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	full := errors.New("no space")
	calls := 0
	_, err = Import(t.Context(), Request{Source: source, Database: database, CheckSpace: func(history.ImportSpace) error {
		if calls++; calls > 1 {
			return full
		}
		return nil
	}})
	if !errors.Is(err, full) {
		t.Fatalf("import without space gave %v", err)
	}
	if after := open(t, database); len(after.networks) != 0 || len(after.buffers) != 0 {
		t.Fatal("a failed import left data behind")
	}
}

func saved(change func(*backlog.QuasselNetwork)) backlog.QuasselNetwork {
	n := backlog.QuasselNetwork{Name: "Libera", Nick: "soup", Connected: true, Servers: []backlog.QuasselServer{{Host: "irc.libera.test", Port: 6697, TLS: true, VerifyCert: true}}}
	change(&n)
	return n
}

func TestConvertSaysWhatDoesNotCarryOver(t *testing.T) {
	converted := convert(saved(func(n *backlog.QuasselNetwork) {
		n.Certificate, n.SASL = true, true
		n.Servers = []backlog.QuasselServer{{Host: "irc.libera.test", Port: 6697, TLS: true, Proxy: true}, {Host: "irc2.libera.test", Password: "other-pass"}}
		n.Perform = []string{"/oper soup oper-secret"}
		n.Rooms = []backlog.QuasselRoom{{Encrypted: true}}
	}))
	for _, expected := range []string{"client certificate", "account password", "TLS certificate", "proxy", "irc2.libera.test:6667", "Blowfish", "/oper"} {
		if !slices.ContainsFunc(converted.notes, func(note string) bool { return strings.Contains(note, expected) }) {
			t.Errorf("no note mentions %s: %q", expected, converted.notes)
		}
	}
	for _, note := range converted.notes {
		if strings.Contains(note, "oper-secret") || strings.Contains(note, "other-pass") {
			t.Errorf("a note shows a secret: %q", note)
		}
	}
	if notes := convert(saved(func(*backlog.QuasselNetwork) {})).notes; len(notes) != 0 {
		t.Errorf("a plain network has notes: %q", notes)
	}
}

func TestConvertRefusesNetworksItCannotConnect(t *testing.T) {
	for name, change := range map[string]func(*backlog.QuasselNetwork){
		"no server":   func(n *backlog.QuasselNetwork) { n.Servers = nil },
		"no identity": func(n *backlog.QuasselNetwork) { n.Nick = "" },
		"odd nick":    func(n *backlog.QuasselNetwork) { n.Nick = "two words" },
	} {
		if convert(saved(change)).invalid == "" {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestConvertPicksOneSignIn(t *testing.T) {
	identify := func(service string) func(*backlog.QuasselNetwork) {
		return func(n *backlog.QuasselNetwork) { n.IdentifyService, n.IdentifyPassword = service, "service-pass" }
	}
	for _, check := range []struct {
		name, account, password string
		invites                 []string
		change                  func(*backlog.QuasselNetwork)
	}{
		{"NickServ", "", "service-pass", nil, identify("nickserv")},
		{"another service", "", "", []string{"AuthServ IDENTIFY service-pass"}, identify("AuthServ")},
		{"SASL first", "soup", "sasl", nil, func(n *backlog.QuasselNetwork) {
			identify("NickServ")(n)
			n.SASL, n.SASLAccount, n.SASLPassword = true, "soup", "sasl"
		}},
		{"SASL turned off", "", "", nil, func(n *backlog.QuasselNetwork) { n.SASLAccount, n.SASLPassword = "soup", "sasl" }},
		{"perform list", "other", "typed", nil, func(n *backlog.QuasselNetwork) { n.Perform = []string{"/ns identify other typed"} }},
	} {
		config := convert(saved(check.change)).config
		invites, _ := config.InviteLines(false)
		if config.Account != check.account || config.Secrets.AccountPassword != check.password || !slices.Equal(invites, check.invites) {
			t.Errorf("%s gave %q %q %q", check.name, config.Account, config.Secrets.AccountPassword, invites)
		}
	}
}

func TestConvertKeepsProxiedNetworksDisconnected(t *testing.T) {
	proxied := convert(saved(func(n *backlog.QuasselNetwork) { n.Servers[0].Proxy = true }))
	if !proxied.config.Disabled {
		t.Error("a network that used a proxy would connect directly")
	}
	fallback := convert(saved(func(n *backlog.QuasselNetwork) {
		n.Servers = append(n.Servers, backlog.QuasselServer{Host: "irc2.libera.test", Proxy: true})
	}))
	if !fallback.config.Disabled || !slices.ContainsFunc(fallback.notes, func(note string) bool { return strings.Contains(note, "proxy") }) {
		t.Errorf("a network whose second server used a proxy: disabled %v, notes %q", fallback.config.Disabled, fallback.notes)
	}
	if convert(saved(func(*backlog.QuasselNetwork) {})).config.Disabled {
		t.Error("a connected network without a proxy stays disconnected")
	}
}

func TestConvertTakesMissingChannelKeysFromThePerformList(t *testing.T) {
	converted := convert(saved(func(n *backlog.QuasselNetwork) {
		n.Rooms = []backlog.QuasselRoom{
			{ID: 1, Name: "#Locked", Kind: domain.BufferChannel, Joined: true},
			{ID: 2, Name: "#kept", Kind: domain.BufferChannel, Joined: true, Key: "saved"},
		}
		n.Perform = []string{"/join #locked,#kept fresh,stale", "/join #locked"}
	}))
	if len(converted.config.Channels) != 2 {
		t.Fatalf("channels %v", converted.config.Channels)
	}
	if keys := converted.config.Secrets.ChannelKeys; len(keys) != 2 || keys["#Locked"] != "fresh" || keys["#kept"] != "saved" {
		t.Fatalf("channel keys %v", keys)
	}
}

func TestConvertReportsNamesThatBecomeOneConversation(t *testing.T) {
	converted := convert(saved(func(n *backlog.QuasselNetwork) {
		n.Rooms = []backlog.QuasselRoom{
			{ArchiveRoom: history.ArchiveRoom{ID: 1, Name: "#room[1]", Kind: domain.BufferChannel}, Joined: true},
			{ArchiveRoom: history.ArchiveRoom{ID: 2, Name: "#other", Kind: domain.BufferChannel}, Joined: true},
		}
		n.Perform = []string{"/join #room{1} secret", "/join #OTHER"}
	}))
	if len(converted.notes) != 1 || !strings.Contains(converted.notes[0], "#room[1] and #room{1}") {
		t.Errorf("notes %q", converted.notes)
	}
	if keys := converted.config.Secrets.ChannelKeys; len(keys) != 0 {
		t.Errorf("a channel took the key of another: %v", keys)
	}
}
