package lounge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

const (
	currentSchema = `CREATE TABLE messages (id INTEGER PRIMARY KEY AUTOINCREMENT, network TEXT, channel TEXT, time INTEGER, type TEXT, msg TEXT)`
	legacySchema  = `CREATE TABLE messages (network TEXT, channel TEXT, time INTEGER, type TEXT, msg TEXT)`

	libera = "8f6a2d1c-0b7e-4c55-9a43-1d2e3f4a5b6c"
	gone   = "00000000-1111-2222-3333-444444444444"

	crashHome     = "BLABBRR__LOUNGE_CRASH_HOME"
	crashDatabase = "BLABBRR__LOUNGE_CRASH_DATABASE"
)

const soup = `{
	"password": "$2a$11$not-a-real-hash",
	"log": true,
	"sessions": {},
	"clientSettings": {},
	"networks": [
		{
			"uuid": "8f6a2d1c-0b7e-4c55-9a43-1d2e3f4a5b6c",
			"awayMessage": "",
			"nick": "soup",
			"name": "Libera",
			"host": "irc.libera.test",
			"port": 6697,
			"tls": true,
			"userDisconnected": false,
			"rejectUnauthorized": true,
			"password": "",
			"username": "soup",
			"realname": "soup",
			"leaveMessage": "",
			"sasl": "plain",
			"saslAccount": "soup",
			"saslPassword": "sasl-secret",
			"commands": ["/msg Gatekeeper !invite soup door-key", "/mode soup +x"],
			"ignoreList": [],
			"proxyHost": "",
			"proxyPort": 1080,
			"proxyUsername": "",
			"proxyEnabled": false,
			"proxyPassword": "",
			"channels": [
				{"name": "#Lounge", "muted": false, "key": ""},
				{"name": "#vault", "muted": true, "key": "open-sesame"},
				{"name": "Mira", "muted": false, "type": "query"}
			]
		},
		{
			"uuid": "5e4d3c2b-1a09-4f8e-8d7c-6b5a49382716",
			"nick": "soup",
			"name": "Harbor",
			"host": "irc.harbor.test",
			"port": 6667,
			"tls": false,
			"userDisconnected": true,
			"rejectUnauthorized": false,
			"password": "server-pass",
			"sasl": "",
			"commands": ["/ns identify soupy nick-secret"],
			"channels": [{"name": "#dock", "muted": false, "key": ""}]
		}
	]
}`

type home struct {
	t   testing.TB
	dir string
}

type row struct {
	network string
	channel string
	at      int64
	kind    string
	msg     string
}

func newHome(t testing.TB, users map[string]string) home {
	t.Helper()
	dir := t.TempDir()
	for _, folder := range []string{"users", "logs"} {
		if err := os.Mkdir(filepath.Join(dir, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range users {
		if err := os.WriteFile(filepath.Join(dir, "users", name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home{t: t, dir: dir}
}

func (h home) log(user, schema string, rows ...row) {
	h.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(h.dir, "logs", user+".sqlite3"))
	if err != nil {
		h.t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(h.t.Context(), nil)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := tx.ExecContext(h.t.Context(), schema); err != nil {
		h.t.Fatal(err)
	}
	for _, each := range rows {
		if _, err := tx.ExecContext(h.t.Context(),
			`INSERT INTO messages (network, channel, time, type, msg) VALUES (?, ?, ?, ?, ?)`,
			each.network, each.channel, each.at, each.kind, each.msg); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		h.t.Fatal(err)
	}
}

func minute(count int) int64 {
	return time.Date(2025, 3, 9, 18, 0, 0, 0, time.UTC).Add(time.Duration(count) * time.Minute).UnixMilli()
}

func TestFreshImportProtectsRecentLinesAndPreservesSearch(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup})
	rows := make([]row, 4608)
	for i := range rows {
		rows[i] = row{libera, fmt.Sprintf("#room%d", i%2), minute(i), "message", fmt.Sprintf(`{"from":{"nick":"reader"},"text":"Test announcement in archive %d","self":false}`, i)}
	}
	source.log("soup", currentSchema, rows...)
	options := &history.CompactOptions{Days: 7, Recent: 2048, AnnounceSource: func(_ string, room string) string {
		if room == "#room0" {
			return "fixture"
		}
		return ""
	}}
	for _, want := range []int64{0, 256, 512} {
		name := filepath.Join(t.TempDir(), "history.db")
		request := Request{Database: name, Home: source.dir}
		if want > 0 {
			options.All = want == 512
			request.Compression = options
		}
		report, err := Import(t.Context(), request)
		if err != nil || report.Lines != len(rows) {
			t.Fatalf("imported %d: %v", report.Lines, err)
		}
		if err := history.Verify(t.Context(), name); err != nil {
			t.Fatal(err)
		}
		stats, err := history.Inspect(t.Context(), name)
		if err != nil || stats.Packed != want {
			t.Fatalf("expected %d, got %+v: %v", want, stats, err)
		}
	}
}

func BenchmarkImport(b *testing.B) {
	source := newHome(b, map[string]string{"soup": soup})
	rows := make([]row, 120_000)
	for i := range rows {
		rows[i] = row{libera, fmt.Sprintf("#room%d", i%40), minute(i), "message",
			fmt.Sprintf(`{"from":{"mode":"","nick":"reader%d"},"text":"Here's a message %d %s","self":false}`, i%37, i, strings.Repeat("more chat ", i%12))}
	}
	source.log("soup", currentSchema, rows...)
	for b.Loop() {
		report, err := Import(b.Context(), Request{Database: filepath.Join(b.TempDir(), "history.db"), Home: source.dir})
		if err != nil || report.Lines != len(rows) {
			b.Fatalf("imported %d of %d lines: %v", report.Lines, len(rows), err)
		}
	}
}

func conversation() []row {
	return []row{
		{libera, "#lounge", minute(1), "join", `{"from":{"mode":"","nick":"mira"},"hostmask":"mira@host.test","self":false}`},
		{libera, "#lounge", minute(2), "message", `{"from":{"mode":"@","nick":"mira"},"text":"evening \u0002all\u0002","self":false,"msgid":"abc123"}`},
		{libera, "#lounge", minute(3), "message", `{"from":{"mode":"","nick":"soup"},"text":"hello mira","self":true}`},
		{libera, "#lounge", minute(4), "message", `{"from":{"mode":"+","nick":"zeph"},"text":"soup: ping","self":false,"highlight":true}`},
		{libera, "#lounge", minute(5), "action", `{"from":{"mode":"","nick":"zeph"},"text":"waves","self":false}`},
		{libera, "#lounge", minute(6), "nick", `{"from":{"mode":"","nick":"zeph"},"new_nick":"zephyr","self":false}`},
		{libera, "#lounge", minute(7), "kick", `{"from":{"mode":"@","nick":"mira"},"target":{"mode":"","nick":"troll"},"text":"enough","self":false,"highlight":true}`},
		{libera, "#lounge", minute(8), "mode", `{"from":{"mode":"@","nick":"mira"},"text":"+v zephyr","self":false}`},
		{libera, "#lounge", minute(9), "topic", `{"from":{"mode":"@","nick":"mira"},"text":"Be kind","self":false}`},
		{libera, "#lounge", minute(10), "part", `{"from":{"mode":"","nick":"zephyr"},"text":"bye","self":false}`},
		{libera, "#lounge", minute(11), "quit", `{"from":{"mode":"","nick":"mira"},"text":"Quit: sleep","self":false}`},
		{libera, "#lounge", minute(12), "away", `{"from":{"mode":"","nick":"mira"},"text":"afk","self":false}`},
		{libera, "#lounge", minute(13), "message", `{"from":"","text":"broken"}`},
		{libera, "mira", minute(14), "message", `{"from":{"mode":"","nick":"soup"},"text":"private hello","self":true}`},
		{libera, "mira", minute(15), "message", `{"from":{"mode":"","nick":"Mira"},"text":"private reply","self":false,"highlight":true}`},
		{libera, "#old", minute(16), "message", `{"from":{"mode":"","nick":"ghost"},"text":"from a channel that was left","self":false}`},
		{libera, "nickserv", minute(17), "notice", `{"from":{"mode":"","nick":"NickServ"},"text":"You are now identified","self":false,"highlight":true}`},
		{libera, "wren", minute(18), "message", `{"from":{"mode":"","nick":"Wren"},"text":"are you there","self":false}`},
		{gone, "#nowhere", minute(19), "message", `{"from":{"mode":"","nick":"ghost"},"text":"from a network that was removed","self":false}`},
	}
}

type imported struct {
	t        *testing.T
	store    *history.Store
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
	return imported{t: t, store: store, reader: store.Reader(), networks: networks, buffers: buffers}
}

func (i imported) network(name string) domain.Network {
	i.t.Helper()
	index := slices.IndexFunc(i.networks, func(network domain.Network) bool { return network.Config.Name == name })
	if index < 0 {
		i.t.Fatalf("no network %q among %d", name, len(i.networks))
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
	source := newHome(t, map[string]string{"soup": soup})
	source.log("soup", currentSchema, conversation()...)
	database := filepath.Join(t.TempDir(), "snug.db")

	report, err := Import(t.Context(), Request{Database: database, Home: source.dir})
	if err != nil {
		t.Fatal(err)
	}
	if report.User != "soup" || !report.HasHistory || report.Imported() != 2 || report.Lines != 16 || report.Unreadable != 1 {
		t.Fatalf("report = %+v", report)
	}
	for _, file := range []string{database, database + "-wal"} {
		stored, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		for _, credential := range []string{"sasl-secret", "nick-secret", "server-pass", "open-sesame", "door-key"} {
			if bytes.Contains(stored, []byte(credential)) {
				t.Fatalf("%s holds the imported credential %q in the clear", filepath.Base(file), credential)
			}
		}
	}
	if got := report.Networks[0]; got.Name != "Libera" || got.Channels != 2 || got.Lines != 16 ||
		len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "/mode") || strings.Contains(got.Notes[0], "+x") {
		t.Fatalf("Libera report = %+v", got)
	}

	after := open(t, database)
	liberaConfig := after.network("Libera").Config
	if liberaConfig.Address != "irc.libera.test:6697" || !liberaConfig.TLS || liberaConfig.Nick != "soup" || liberaConfig.Disabled ||
		liberaConfig.Account != "soup" || liberaConfig.Secrets.AccountPassword != "sasl-secret" || liberaConfig.Secrets.ServerPassword != "" {
		t.Fatalf("Libera config = %+v", liberaConfig)
	}
	if want := []domain.ChannelConfig{{Name: "#Lounge"}, {Name: "#vault", Muted: true}}; !slices.Equal(liberaConfig.Channels, want) {
		t.Fatalf("Libera channels = %+v, want %+v", liberaConfig.Channels, want)
	}
	if got := liberaConfig.Secrets.ChannelKeys; len(got) != 1 || got["#vault"] != "open-sesame" {
		t.Fatalf("Libera channel keys = %v", got)
	}
	if got, _ := liberaConfig.InviteLines(false); !slices.Equal(got, []string{"Gatekeeper !invite soup door-key"}) {
		t.Fatalf("Libera invite commands = %q, want the Gatekeeper invite", got)
	}
	harbor := after.network("Harbor").Config
	if harbor.Address != "irc.harbor.test:6667" || harbor.TLS || !harbor.Disabled || harbor.Account != "soupy" ||
		harbor.Secrets.AccountPassword != "nick-secret" || harbor.Secrets.ServerPassword != "server-pass" || len(harbor.Invites) != 0 {
		t.Fatalf("Harbor config = %+v secrets = %+v", harbor, harbor.Secrets)
	}

	wantLounge := []string{
		"join <mira> ",
		"message <mira> evening all",
		"message <soup> hello mira",
		"message <zeph> soup: ping",
		"action <zeph> waves",
		"nick <zeph> zephyr",
		"kick <mira> troll enough",
		"mode <mira> +v zephyr",
		"topic <mira> Be kind",
		"part <zephyr> bye",
		"quit <mira> Quit: sleep",
	}
	if got := after.lines("Libera", "#Lounge"); !slices.Equal(got, wantLounge) {
		t.Fatalf("#Lounge =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(wantLounge, "\n"))
	}
	page, err := after.reader.Page(t.Context(), after.buffer("Libera", "#Lounge").ID, history.Latest(), 100)
	if err != nil {
		t.Fatal(err)
	}
	evening, hello, ping := page.Messages[1], page.Messages[2], page.Messages[3]
	if evening.Role != domain.RoleOp || evening.Time != domain.UnixMilli(minute(2)) || len(evening.Style) != 2 || !evening.Style[1].Bold || evening.Self {
		t.Fatalf("styled line = %+v", evening)
	}
	if !hello.Self || hello.Highlight || !ping.Highlight || ping.Role != domain.RoleVoice {
		t.Fatalf("own line = %+v, mention = %+v", hello, ping)
	}
	if kick := page.Messages[6]; kick.Highlight {
		t.Fatalf("a kick that The Lounge highlighted counts as a mention: %+v", kick)
	}
	if got, want := after.lines("Libera", "Mira"), []string{"message <soup> private hello", "message <Mira> private reply"}; !slices.Equal(got, want) {
		t.Fatalf("private chat = %q, want %q", got, want)
	}
	if got, want := after.lines("Libera", "Wren"), []string{"message <Wren> are you there"}; !slices.Equal(got, want) {
		t.Fatalf("chat that The Lounge had closed = %q, want %q", got, want)
	}
	if got, want := after.lines("Libera", domain.ServerBufferName), []string{"notice <NickServ> You are now identified"}; !slices.Equal(got, want) {
		t.Fatalf("server buffer = %q, want %q", got, want)
	}
	notices, err := after.reader.Page(t.Context(), after.buffer("Libera", domain.ServerBufferName).ID, history.Latest(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if notices.Messages[0].Highlight {
		t.Fatalf("a notice that The Lounge kept in a private chat counts as a mention: %+v", notices.Messages[0])
	}
	if left := after.buffer("Libera", "#old"); !left.Closed || left.Kind != domain.BufferChannel {
		t.Fatalf("a channel that was left = %+v, want it closed", left)
	}
	if vault := after.buffer("Libera", "#vault"); !vault.Muted || vault.Closed {
		t.Fatalf("#vault = %+v, want it muted and open", vault)
	}
	for _, buffer := range after.buffers {
		if buffer.Unread != 0 || buffer.Mentions != 0 || buffer.ReadUpTo != buffer.Newest {
			t.Fatalf("%s arrives unread: %+v", buffer.Name, buffer)
		}
	}
	found, err := after.reader.Search(t.Context(), history.SearchRequest{Text: "private reply"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Hits) != 1 || found.Hits[0].Nick != "Mira" {
		t.Fatalf("search hits = %+v", found.Hits)
	}
}

func TestImportReadsHistoryFromBeforeTheLoungeNumberedItsRows(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup})
	source.log("soup", legacySchema,
		row{libera, "#lounge", minute(2), "message", `{"from":{"mode":"","nick":"mira"},"text":"second","self":false}`},
		row{libera, "#lounge", minute(1), "message", `{"from":{"mode":"","nick":"mira"},"text":"first","self":false}`},
		row{libera, "#lounge", minute(2), "message", `{"from":{"mode":"","nick":"mira"},"text":"third","self":false}`},
	)
	database := filepath.Join(t.TempDir(), "snug.db")
	if _, err := Import(t.Context(), Request{Database: database, Home: source.dir, User: "soup"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"message <mira> first", "message <mira> second", "message <mira> third"}
	if got := open(t, database).lines("Libera", "#Lounge"); !slices.Equal(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
}

func TestImportFindsChannelsThatJavaScriptLowercasesDifferently(t *testing.T) {
	source := newHome(t, map[string]string{"soup": `{"networks": [{
		"uuid": "` + libera + `", "name": "Libera", "host": "irc.libera.test", "nick": "soup",
		"channels": [{"name": "#ΟΔΟΣ"}, {"name": "#İRC"}, {"name": "#σ"}, {"name": "#ς"}]
	}]}`})
	source.log("soup", currentSchema,
		row{libera, "#οδος", minute(1), "message", `{"from":{"mode":"","nick":"mira"},"text":"final sigma","self":false}`},
		row{libera, "#i̇rc", minute(2), "message", `{"from":{"mode":"","nick":"mira"},"text":"dotted capital","self":false}`},
		row{libera, "#ς", minute(3), "message", `{"from":{"mode":"","nick":"mira"},"text":"in the final sigma channel","self":false}`},
		row{libera, "#σ", minute(4), "message", `{"from":{"mode":"","nick":"mira"},"text":"in the sigma channel","self":false}`},
		row{libera, "χρηστος", minute(5), "message", `{"from":{"mode":"","nick":"ΧΡΗΣΤΟΣ"},"text":"private","self":false}`},
		row{libera, "χρηστος", minute(6), "message", `{"from":{"mode":"","nick":"soup"},"text":"answer","self":true}`},
	)
	database := filepath.Join(t.TempDir(), "snug.db")
	if _, err := Import(t.Context(), Request{Database: database, Home: source.dir}); err != nil {
		t.Fatal(err)
	}
	after := open(t, database)
	if got, want := after.lines("Libera", "#ΟΔΟΣ"), []string{"message <mira> final sigma"}; !slices.Equal(got, want) {
		t.Fatalf("#ΟΔΟΣ = %q, want %q", got, want)
	}
	if got, want := after.lines("Libera", "#İRC"), []string{"message <mira> dotted capital"}; !slices.Equal(got, want) {
		t.Fatalf("#İRC = %q, want %q", got, want)
	}
	if got, want := after.lines("Libera", "#σ"), []string{"message <mira> in the sigma channel"}; !slices.Equal(got, want) {
		t.Fatalf("#σ = %q, want %q", got, want)
	}
	if got, want := after.lines("Libera", "#ς"), []string{"message <mira> in the final sigma channel"}; !slices.Equal(got, want) {
		t.Fatalf("#ς = %q, want %q", got, want)
	}
	if got, want := after.lines("Libera", "ΧΡΗΣΤΟΣ"), []string{"message <ΧΡΗΣΤΟΣ> private", "message <soup> answer"}; !slices.Equal(got, want) {
		t.Fatalf("private chat = %q, want %q", got, want)
	}
	if len(after.buffers) != 5 {
		t.Fatalf("%d buffers, want four channels and a private chat", len(after.buffers))
	}
	for _, buffer := range after.buffers {
		if buffer.Closed {
			t.Fatalf("history went to a second, closed %s", buffer.Name)
		}
	}
}

func TestImportWithoutHistoryStillCopiesNetworks(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup})
	database := filepath.Join(t.TempDir(), "snug.db")
	report, err := Import(t.Context(), Request{Database: database, Home: source.dir})
	if err != nil {
		t.Fatal(err)
	}
	if report.HasHistory || report.Lines != 0 || report.Imported() != 2 {
		t.Fatalf("report = %+v", report)
	}
	after := open(t, database)
	if got := after.buffer("Libera", "Mira"); got.Kind != domain.BufferQuery {
		t.Fatalf("open private chat = %+v", got)
	}
}

func TestImportAgainSkipsNetworksThatExist(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup})
	source.log("soup", currentSchema, conversation()...)
	database := filepath.Join(t.TempDir(), "snug.db")
	if _, err := Import(t.Context(), Request{Database: database, Home: source.dir}); err != nil {
		t.Fatal(err)
	}
	again, err := Import(t.Context(), Request{Database: database, Home: source.dir})
	if err != nil {
		t.Fatal(err)
	}
	if again.Imported() != 0 || again.Lines != 0 || again.Networks[0].Skipped == "" || again.Networks[1].Skipped == "" {
		t.Fatalf("second report = %+v", again)
	}
	after := open(t, database)
	if len(after.networks) != 2 || len(after.lines("Libera", "#Lounge")) != 11 {
		t.Fatalf("after a second import: %d networks, %d lines in #Lounge", len(after.networks), len(after.lines("Libera", "#Lounge")))
	}
}

func TestImportKeepsNetworksThatBlabbrrAlreadyHas(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup})
	source.log("soup", currentSchema, conversation()...)
	database := filepath.Join(t.TempDir(), "snug.db")
	mine := domain.NetworkConfig{Name: "libera", Address: "irc.mine.test:6697", Nick: "mine"}
	err := history.Offline(t.Context(), database, "", nil, func(ctx context.Context, batch *history.Batch) error {
		_, err := batch.AddNetwork(ctx, mine)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	report, err := Import(t.Context(), Request{Database: database, Home: source.dir})
	if err != nil {
		t.Fatal(err)
	}
	if report.Imported() != 1 || report.Lines != 0 || report.Networks[0].Skipped == "" || report.Networks[1].Skipped != "" {
		t.Fatalf("report = %+v", report)
	}
	after := open(t, database)
	if kept := after.network("libera").Config; kept.Address != mine.Address || kept.Nick != mine.Nick {
		t.Fatalf("existing network changed: %+v", kept)
	}
	if len(after.networks) != 2 {
		t.Fatalf("networks = %d, want the existing one and Harbor", len(after.networks))
	}
}

func TestImportRefusesWhileTheServerHasTheDatabaseOpen(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup})
	database := filepath.Join(t.TempDir(), "snug.db")
	store, err := history.Open(t.Context(), database)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Import(t.Context(), Request{Database: database, Home: source.dir})
	if !errors.Is(err, history.ErrInUse) {
		t.Fatalf("import beside a running server: %v, want ErrInUse", err)
	}
	networks, err := store.Networks(t.Context())
	if err != nil || len(networks) != 0 {
		t.Fatalf("networks = %d, err = %v", len(networks), err)
	}
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(t.Context(), Request{Database: database, Home: source.dir}); err != nil {
		t.Fatalf("import after the server stopped: %v", err)
	}
}

func TestImportLeavesNothingWhenTheHistoryCannotBeRead(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup})
	if err := os.WriteFile(filepath.Join(source.dir, "logs", "soup.sqlite3"), []byte("this is not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(t.TempDir(), "snug.db")
	if _, err := Import(t.Context(), Request{Database: database, Home: source.dir}); err == nil {
		t.Fatal("import of unreadable history succeeded")
	}
	if after := open(t, database); len(after.networks) != 0 || len(after.buffers) != 0 {
		t.Fatalf("a failed import left %d networks and %d buffers", len(after.networks), len(after.buffers))
	}
}

func TestLogReaderReleasesTheSourceWhenWritingStops(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup})
	rows := make([]row, 512)
	for i := range rows {
		rows[i] = row{libera, "#lounge", minute(i), "message", `{"from":{"nick":"mira"},"text":"hello"}`}
	}
	source.log("soup", currentSchema, rows...)
	path := filepath.Join(source.dir, "logs", "soup.sqlite3")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stopped := errors.New("write failed")
	calls := 0
	_, err := readLog(ctx, path, func(loggedLine) error {
		calls++
		return stopped
	})
	if !errors.Is(err, stopped) || calls != 1 || ctx.Err() != nil {
		t.Fatalf("read stopped after %d calls with %v (context %v)", calls, err, ctx.Err())
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "BEGIN EXCLUSIVE; ROLLBACK"); err != nil {
		t.Fatalf("could not reclaim the source log: %v", err)
	}
}

func TestImportThatDiesHalfwayLeavesNothingAndCanRunAgain(t *testing.T) {
	if os.Getenv(crashHome) != "" {
		_, err := Import(t.Context(), Request{Database: os.Getenv(crashDatabase), Home: os.Getenv(crashHome)})
		t.Fatalf("the import finished before it was killed: %v", err)
	}
	if testing.Short() {
		t.Skip("kills a child process")
	}
	source := newHome(t, map[string]string{"soup": soup})
	rows := make([]row, 0, 150_000)
	for index := range cap(rows) {
		rows = append(rows, row{libera, "#lounge", minute(index), "message",
			fmt.Sprintf(`{"from":{"mode":"","nick":"mira"},"text":"line %d %s","self":false}`, index, strings.Repeat("padding ", 20))})
	}
	source.log("soup", currentSchema, rows...)
	database := filepath.Join(t.TempDir(), "snug.db")

	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestImportThatDiesHalfwayLeavesNothingAndCanRunAgain$") //nolint:gosec // G204: the test runs its own binary again
	child.Env = append(os.Environ(), crashHome+"="+source.dir, crashDatabase+"="+database)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	var ended error
	exited := make(chan struct{})
	go func() {
		ended = child.Wait()
		close(exited)
	}()
	deadline := time.After(30 * time.Second)
	for written := false; !written; {
		select {
		case <-exited:
			t.Fatalf("the import ended before any history was written: %v", ended)
		case <-deadline:
			_ = child.Process.Kill()
			t.Fatal("the import wrote no history in 30 seconds")
		case <-time.After(2 * time.Millisecond):
			info, err := os.Stat(database + "-wal")
			written = err == nil && info.Size() > 1<<20
		}
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if <-exited; ended == nil {
		t.Fatal("the import ended on its own before the kill")
	}

	store, err := history.Open(t.Context(), database)
	if err != nil {
		t.Fatal(err)
	}
	networks, listErr := store.Networks(t.Context())
	buffers, buffersErr := store.Reader().Buffers(t.Context())
	if err := errors.Join(listErr, buffersErr, store.Close(t.Context())); err != nil {
		t.Fatal(err)
	}
	if len(networks) != 0 || len(buffers) != 0 {
		t.Fatalf("a killed import left %d networks and %d buffers", len(networks), len(buffers))
	}
	var progress []int
	report, err := Import(t.Context(), Request{Database: database, Home: source.dir, Progress: func(lines int) { progress = append(progress, lines) }})
	if err != nil {
		t.Fatal(err)
	}
	if report.Lines != len(rows) || report.Imported() != 2 {
		t.Fatalf("the import after the crash copied %d lines of %d and %d networks", report.Lines, len(rows), report.Imported())
	}
	if !slices.Equal(progress, []int{100_000}) {
		t.Fatalf("progress reports = %v, want one at 100000 lines", progress)
	}
}

func TestImportAsksWhichUserWhenTheLoungeHasSeveral(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup, "mira": `{"networks": []}`})
	database := filepath.Join(t.TempDir(), "snug.db")
	if _, err := Import(t.Context(), Request{Database: database, Home: source.dir}); !errors.Is(err, ErrAskUser) || !strings.Contains(err.Error(), "mira, soup") {
		t.Fatalf("import without a user: %v, want ErrAskUser naming both", err)
	}
	if _, err := Import(t.Context(), Request{Database: database, Home: source.dir, User: "nobody"}); !errors.Is(err, ErrNoUser) {
		t.Fatalf("import of a missing user: %v, want ErrNoUser", err)
	}
	if _, err := Import(t.Context(), Request{Database: database, Home: filepath.Join(source.dir, "users")}); !errors.Is(err, ErrNoHome) {
		t.Fatalf("import from a folder without users: %v, want ErrNoHome", err)
	}
	report, err := Import(t.Context(), Request{Database: database, Home: source.dir, User: "mira"})
	if err != nil || report.User != "mira" || len(report.Networks) != 0 {
		t.Fatalf("import of mira: %+v, %v", report, err)
	}
}

func TestImportRollsBackWhenStorageRunsOut(t *testing.T) {
	source := newHome(t, map[string]string{"soup": soup})
	lines := make([]row, 8193)
	for i := range lines {
		lines[i] = row{libera, "#lounge", minute(i), "message", `{"from":{"nick":"mira"},"text":"fixture"}`}
	}
	source.log("soup", currentSchema, lines...)
	database := filepath.Join(t.TempDir(), "snug.db")
	low := errors.New("no space")
	checks := 0
	_, err := Import(t.Context(), Request{Database: database, Home: source.dir, CheckSpace: func(space history.ImportSpace) error {
		checks++
		if checks == 1 && (space.Additional <= 0 || space.Database != 0) {
			t.Fatal("missing initial size estimate")
		}
		if checks > 1 && (space.Database <= 0 || space.Additional <= 0) {
			t.Fatalf("missing database or journal growth at check %d: %+v", checks, space)
		}
		if checks == 3 {
			return low
		}
		return nil
	}})
	if !errors.Is(err, low) || checks != 3 {
		t.Fatalf("import check %d: %v", checks, err)
	}
	if after := open(t, database); len(after.networks) != 0 || len(after.buffers) != 0 {
		t.Fatal("failed size check left imported data")
	}
}

func TestImportReservesSpaceForTheLastBatchBeforeCommit(t *testing.T) {
	ctx := t.Context()
	source := newHome(t, map[string]string{"soup": soup})
	lines := make([]row, 8191)
	for i := range lines {
		text := fmt.Sprintf(`{"from":{"nick":"AnnounceBot"},"text":"local generated fixture %x %d"}`, sha256.Sum256([]byte(strconv.Itoa(i))), i)
		lines[i] = row{libera, "#lounge", minute(i), "message", text}
	}
	source.log("soup", currentSchema, lines...)
	database := filepath.Join(t.TempDir(), "snug.db")
	var final history.ImportSpace
	budget := int64(3 << 20)
	req := Request{Database: database, Home: source.dir, CheckSpace: func(space history.ImportSpace) error {
		if space.Database == 0 {
			if space.Additional >= budget {
				t.Fatal("expected the source log to fit")
			}
			return nil
		}
		final = space
		if space.Database > budget {
			return capacity.ErrSpace
		}
		return nil
	}}
	report, err := Import(ctx, req)
	if !errors.Is(err, capacity.ErrSpace) {
		t.Fatalf("imported %d lines, database %d bytes, budget %d: %v", report.Lines, final.Database, budget, err)
	}
	t.Run("rollback", func(t *testing.T) {
		if after := open(t, database); len(after.networks) != 0 || len(after.buffers) != 0 {
			t.Fatal("an oversized final batch left imported data")
		}
	})
	budget = 4 << 20
	if report, err := Import(ctx, req); err != nil || report.Lines != len(lines) {
		t.Fatalf("retry imported %d lines: %v", report.Lines, err)
	}
	info, err := os.Stat(database)
	if err != nil {
		t.Fatal(err)
	}
	if final.Database != info.Size() || final.Additional <= budget {
		t.Fatalf("before commit %+v, database after close %d, budget %d", final, info.Size(), budget)
	}
	other := newHome(t, map[string]string{"soup": strings.Replace(soup, "Libera", "Other", 1)})
	req.Home = other.dir
	req.CheckSpace = func(space history.ImportSpace) error {
		if space.Database == 0 {
			return nil
		}
		if space.Additional <= space.Database-info.Size() || space.Additional >= info.Size() {
			t.Fatalf("expected journal space for the changed pages of an existing database, got %+v", space)
		}
		return capacity.ErrSpace
	}
	if _, err := Import(ctx, req); !errors.Is(err, capacity.ErrSpace) {
		t.Fatalf("accepted a network without room for the journal: %v", err)
	}
	if after := open(t, database); len(after.networks) != 2 {
		t.Fatalf("a failed second import left %d networks", len(after.networks))
	}
}
