package bouncer

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (c chat) command(t *testing.T, buffer domain.BufferID, text string) Sent {
	t.Helper()
	sent, err := c.bouncer.Send(t.Context(), SendRequest{Buffer: buffer, Text: text, ClientTag: "cmd-" + strings.NewReplacer("#", "", "*", "", "?", "", "[", "").Replace(text)})
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return sent
}

func (c chat) told(t *testing.T) []domain.Message {
	t.Helper()
	page, err := c.reader.Page(t.Context(), c.status, history.Latest(), 200)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(page.Messages, func(message domain.Message) bool {
		return message.Kind != domain.KindNotice || message.Nick != "sim.blabbrr.test"
	})
}

func texts(messages []domain.Message) []string {
	read := make([]string, 0, len(messages))
	for _, message := range messages {
		read = append(read, message.Text)
	}
	return read
}

func (c chat) reconnect(t *testing.T) domain.NetworkStatus {
	t.Helper()
	ctx := t.Context()
	network := c.bufferNamed(t, "#lounge").Network
	phase := func(wanted domain.NetworkPhase) func(domain.Event) bool {
		return func(event domain.Event) bool {
			changed, ok := event.(domain.NetworkChanged)
			return ok && changed.Status.Phase == wanted
		}
	}
	settings, err := c.bouncer.NetworkSettings(ctx, network)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.bouncer.SetConnected(ctx, network, false); err != nil {
		t.Fatal(err)
	}
	c.waitFor(t, "the network to stop", phase(domain.PhaseStopped))
	waitForMemberToLeave(t, c.server, "#lounge", settings.Nick)
	if _, err := c.bouncer.SetConnected(ctx, network, true); err != nil {
		t.Fatal(err)
	}
	return c.waitFor(t, "the network to be ready again", phase(domain.PhaseReady)).(domain.NetworkChanged).Status
}

func waitForMemberToLeave(t *testing.T, server *simnet.Server, channel, nick string) {
	t.Helper()
	poll := time.Tick(5 * time.Millisecond)
	deadline := time.After(5 * time.Second)
	for slices.Contains(server.Members(channel), nick) {
		select {
		case <-poll:
		case <-deadline:
			t.Fatalf("%s never left %s", nick, channel)
		}
	}
}

func TestWhoisAnswersInTheServerBufferWithoutPingingYou(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	started.server.Join("zeph", "#lounge")
	started.server.SignIn("zeph", "zephacct")
	if sent := started.command(t, started.lounge, "/whois ZEPH"); len(sent.Messages) != 0 || sent.Note != "The answer is in the server buffer." {
		t.Fatalf("whois from a channel gave %+v, want only word of where the answer is", sent)
	}
	want := []string{
		"zeph is zeph@zeph.sim (zeph of Simnet)",
		"zeph is in #lounge",
		"zeph is connected to sim.blabbrr.test (Simnet)",
		"zeph is signed in as zephacct",
		"zeph is using a secure connection",
		"zeph has been idle for 2 minutes, connected since 1 January 2026 00:00 UTC",
	}
	if got := texts(started.told(t)); !slices.Equal(got, want) {
		t.Fatalf("the server buffer reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	if sent := started.command(t, started.status, "/whois reader"); sent.Note != "" {
		t.Fatalf("whois from the server buffer added the note %q, want none beside the answer", sent.Note)
	}
	about := started.told(t)[len(want):]
	if len(about) == 0 || !strings.HasPrefix(about[0].Text, "reader is reader@") {
		t.Fatalf("whois of yourself gave %v", texts(about))
	}
	for _, line := range about {
		if line.Highlight {
			t.Fatalf("an answer about yourself pinged you: %+v", line)
		}
	}

	before := len(started.told(t))
	_, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "/whois nobody", ClientTag: "w-3"})
	if !errors.Is(err, ErrRefused) || !strings.HasSuffix(err.Error(), ": No such nick/channel") || len(started.told(t)) != before {
		t.Fatalf("whois of someone who is not there said %v, want the refusal of the network and no line", err)
	}
}

func TestWhoisInAPrivateChatAsksAboutThePersonThere(t *testing.T) {
	started := startChat(t)
	started.server.Hold("zeph")
	opened := started.command(t, started.status, "/query zeph hi")
	started.command(t, opened.Opened, "/whois")
	if got := texts(started.told(t)); len(got) == 0 || got[0] != "zeph is zeph@zeph.sim (zeph of Simnet)" {
		t.Fatalf("a bare /whois in the chat with zeph gave %v, want the answer about zeph", got)
	}
	if _, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: "/whois", ClientTag: "w-bare"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bare /whois in a channel gave %v, want it refused for lack of a nick", err)
	}
}

func TestListShowsTheLargestChannelsInTheServerBuffer(t *testing.T) {
	started := startChat(t)
	for _, nick := range []string{"a", "b", "c"} {
		started.server.Join(nick, "#busy")
	}
	started.server.SetTopic("a", "#busy", "Loud talk")
	if sent := started.command(t, started.lounge, "/list"); len(sent.Messages) != 0 || sent.Note != "The channel list is in the server buffer." {
		t.Fatalf("/list from a channel gave %+v, want only word of where the list is", sent)
	}
	want := []string{"2 channels:", "#busy (3): Loud talk", "#lounge (1)"}
	if got := texts(started.told(t)); !slices.Equal(got, want) {
		t.Fatalf("the server buffer reads %q, want %q", got, want)
	}
	if sent := started.command(t, started.status, "/list #b*"); sent.Note != "" {
		t.Fatalf("/list from the server buffer added the note %q", sent.Note)
	}
	if got := texts(started.told(t))[len(want):]; !slices.Equal(got, []string{"1 channel:", "#busy (3): Loud talk"}) {
		t.Fatalf("/list #b* reads %q, want only #busy", got)
	}
	before := len(started.told(t))
	if sent := started.command(t, started.lounge, "/list #nothing*"); sent.Note != "No channel matches #nothing*." || len(started.told(t)) != before {
		t.Fatalf("a pattern that matches nothing gave %+v, want only the note", sent)
	}
}

func TestALongChannelListSaysHowManyWereLeftOut(t *testing.T) {
	channels := make([]ircconn.Listed, 0, 3)
	for _, name := range []string{"#a", "#b", "#c"} {
		channels = append(channels, ircconn.Listed{Name: name, People: 4})
	}
	for _, check := range []struct {
		name    string
		listing ircconn.Listing
		want    string
	}{
		{"everything fits", ircconn.Listing{Channels: channels, Total: 3, Complete: true}, "3 channels:"},
		{"more than is shown", ircconn.Listing{Channels: channels, Total: 900, Complete: true}, "The 3 largest of 900 channels. For others, add a pattern, such as /list *linux*."},
		{"the server stopped part way", ircconn.Listing{Channels: channels, Total: 900}, "The server did not finish its list in time. The 3 largest channels that arrived:"},
	} {
		if got := listLines(check.listing); len(got) != 4 || got[0] != check.want || got[1] != "#a (4)" {
			t.Errorf("%s: the list reads %q, want it headed %q", check.name, got, check.want)
		}
	}
}

func TestIdleTimeReadsInTheLargestUnitThatFits(t *testing.T) {
	for _, check := range []struct {
		idle time.Duration
		want string
	}{
		{0, "0 seconds"},
		{time.Second, "1 second"},
		{59 * time.Second, "59 seconds"},
		{time.Minute, "1 minute"},
		{59*time.Minute + 59*time.Second, "59 minutes"},
		{time.Hour, "1 hour"},
		{47 * time.Hour, "47 hours"},
		{48 * time.Hour, "2 days"},
		{30 * 24 * time.Hour, "30 days"},
	} {
		if got := spell(check.idle); got != check.want {
			t.Errorf("spell(%s) = %q, want %q", check.idle, got, check.want)
		}
	}
	if got := idleLine([]string{"30", "seconds idle"}); got != "has been idle for 30 seconds" {
		t.Errorf("an idle time without a sign-on time reads %q", got)
	}
}

func TestNickTakesANewNickAndKeepsItForTheNextConnection(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	network := started.bufferNamed(t, "#lounge").Network
	if sent := started.command(t, started.lounge, "/nick wanderer"); len(sent.Messages) != 0 || sent.Note != "" {
		t.Fatalf("/nick gave %+v, want nothing beside the change itself", sent)
	}
	if settings, err := started.bouncer.NetworkSettings(ctx, network); err != nil || settings.Nick != "wanderer" {
		t.Fatalf("the saved nick is %q (%v), want wanderer", settings.Nick, err)
	}
	if members := started.server.Members("#lounge"); !slices.Contains(members, "wanderer") || slices.Contains(members, "reader") {
		t.Fatalf("the channel holds %v, want wanderer in place of reader", members)
	}

	started.server.Hold("zeph")
	_, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "/nick zeph", ClientTag: "n-2"})
	if !errors.Is(err, ErrRefused) || !strings.HasSuffix(err.Error(), ": Nickname is already in use") {
		t.Fatalf("a taken nick gave %v, want the refusal of the network", err)
	}
	if settings, err := started.bouncer.NetworkSettings(ctx, network); err != nil || settings.Nick != "wanderer" {
		t.Fatalf("after a refused change the saved nick is %q (%v), want wanderer", settings.Nick, err)
	}

	if status := started.reconnect(t); status.Nick != "wanderer" {
		t.Fatalf("the next connection came up as %q, want wanderer", status.Nick)
	}
	if members := started.server.Members("#lounge"); !slices.Contains(members, "wanderer") {
		t.Fatalf("after a reconnect the channel holds %v, want wanderer back", members)
	}
}

func TestANickTheNetworkCutShortIsSavedAsItWasCut(t *testing.T) {
	started := startChatOn(t, simnet.Options{NickLength: 9})
	network := started.bufferNamed(t, "#lounge").Network
	if sent := started.command(t, started.lounge, "/nick wandererofthewoods"); sent.Note != "The network shortened the nick to wanderero." {
		t.Fatalf("/nick past the limit of the network said %q, want word of the shortened nick", sent.Note)
	}
	if settings, err := started.bouncer.NetworkSettings(t.Context(), network); err != nil || settings.Nick != "wanderero" {
		t.Fatalf("the saved nick is %q (%v), want the nick as the network cut it", settings.Nick, err)
	}
	if sent := started.command(t, started.lounge, "/nick wanderero"); sent.Note != "" {
		t.Fatalf("asking for the nick you already have said %q, want nothing", sent.Note)
	}
}

func (c chat) awayReason(t *testing.T) string {
	t.Helper()
	before := len(c.told(t))
	c.command(t, c.status, "/whois reader")
	for _, line := range texts(c.told(t))[before:] {
		if reason, found := strings.CutPrefix(line, "reader is away: "); found {
			return reason
		}
	}
	return ""
}

func TestAnAwayMessageTheNetworkRefusesLeavesTheOneYouHad(t *testing.T) {
	started := startChatOn(t, simnet.Options{AwayLimit: 1})
	if sent := started.command(t, started.lounge, "/away at lunch"); sent.Note == "" || started.awayReason(t) != "at lunch" {
		t.Fatalf("/away gave %+v and the network reads %q, want away at lunch", sent, started.awayReason(t))
	}
	_, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: "/away at dinner", ClientTag: "away-2"})
	if !errors.Is(err, ErrRefused) || !strings.HasSuffix(err.Error(), ": This command could not be completed because it has been used recently, and is rate-limited") {
		t.Fatalf("an away message the network refused gave %v, want the refusal of the network", err)
	}
	started.reconnect(t)
	if got := started.awayReason(t); got != "at lunch" {
		t.Fatalf("after a refused away message and a reconnect the network reads %q, want still at lunch", got)
	}
}

func TestAwayLastsUntilYouAreBack(t *testing.T) {
	started := startChat(t)
	away := func() string { return started.awayReason(t) }
	if sent := started.command(t, started.lounge, "/away at lunch"); sent.Note != "You are marked as away. Type /back when you return." || away() != "at lunch" {
		t.Fatalf("/away gave %+v and the network reads %q, want away with the reason", sent, away())
	}
	started.reconnect(t)
	if got := away(); got != "at lunch" {
		t.Fatalf("after a reconnect the network reads %q, want still away at lunch", got)
	}
	if sent := started.command(t, started.lounge, "/back"); sent.Note != "You are no longer marked as away." || away() != "" {
		t.Fatalf("/back gave %+v and the network reads %q, want no longer away", sent, away())
	}
	started.reconnect(t)
	if got := away(); got != "" {
		t.Fatalf("after /back and a reconnect the network reads %q, want not away", got)
	}
	if sent := started.command(t, started.lounge, "/away"); sent.Note == "" || away() != "Away" {
		t.Fatalf("a bare /away left the network reading %q, want a plain Away", away())
	}
}

func TestIgnoredPeopleStayOutOfEveryConversation(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	told := func(want []string) {
		t.Helper()
		started.waitFor(t, "the ignore list on the network", func(event domain.Event) bool {
			changed, ok := event.(domain.NetworkChanged)
			return ok && slices.Equal(changed.Status.Ignored, want)
		})
	}
	listed := func(want []string) {
		t.Helper()
		snapshot, err := started.bouncer.Snapshot(ctx)
		if err != nil || len(snapshot.Networks) != 1 || !slices.Equal(snapshot.Networks[0].Ignored, want) {
			t.Fatalf("a client that connects reads %+v, %v, want %q ignored", snapshot.Networks, err, want)
		}
	}
	started.server.Join("zeph", "#lounge")
	started.server.Join("mira", "#lounge")
	heard := func(what string) []string {
		t.Helper()
		started.server.Say("zeph", "#lounge", "zeph "+what)
		started.server.Say("zeph", "reader", "zeph whispers "+what)
		started.server.Notice("zeph", "reader", "zeph notes "+what)
		started.server.Say("mira", "#lounge", "mira "+what)
		var said []string
		started.waitFor(t, "mira "+what, func(event domain.Event) bool {
			appended, ok := event.(domain.MessageAppended)
			if ok && appended.Message.Kind.Conversational() {
				said = append(said, appended.Message.Text)
			}
			return ok && appended.Message.Text == "mira "+what
		})
		return said
	}

	if sent := started.command(t, started.lounge, "/ignore"); sent.Note != "Nobody is ignored on this network." {
		t.Fatalf("an empty list reads %q", sent.Note)
	}
	if sent := started.command(t, started.lounge, "/ignore Zeph"); sent.Note != "Ignoring Zeph!*@*. Their messages and notices on this network are dropped." {
		t.Fatalf("/ignore said %q", sent.Note)
	}
	told([]string{"Zeph!*@*"})
	if got := heard("first"); !slices.Equal(got, []string{"mira first"}) {
		t.Fatalf("with zeph ignored the chat heard %q, want only mira", got)
	}
	if sent := started.command(t, started.lounge, "/ignore zeph"); sent.Note != "zeph!*@* is already ignored." {
		t.Fatalf("ignoring the same person twice said %q", sent.Note)
	}
	if sent := started.command(t, started.status, "/ignore"); sent.Note != "Ignored on this network: Zeph!*@*." {
		t.Fatalf("the list reads %q, want the one mask", sent.Note)
	}

	started.reconnect(t)
	listed([]string{"Zeph!*@*"})
	if got := heard("second"); !slices.Equal(got, []string{"mira second"}) {
		t.Fatalf("after a reconnect the chat heard %q, want zeph still ignored", got)
	}

	if sent := started.command(t, started.lounge, "/unignore zeph"); sent.Note != "No longer ignoring zeph!*@*." {
		t.Fatalf("/unignore said %q", sent.Note)
	}
	told(nil)
	if got := heard("third"); !slices.Equal(got, []string{"zeph third", "zeph whispers third", "zeph notes third", "mira third"}) {
		t.Fatalf("with nobody ignored the chat heard %q, want everything zeph and mira said", got)
	}
	for _, text := range []string{"/unignore zeph", "/unignore", "/ignore two words"} {
		if _, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: text, ClientTag: "i-bad"}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s gave %v, want it refused", text, err)
		}
	}
}

func TestTheIgnoreListHasALimit(t *testing.T) {
	started := startChat(t)
	for index := range maxIgnored {
		started.command(t, started.lounge, "/ignore troll"+string(rune('a'+index%26))+strings.Repeat("x", index/26))
	}
	if _, err := started.bouncer.Send(t.Context(), SendRequest{Buffer: started.lounge, Text: "/ignore onemore", ClientTag: "i-full"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "the ignore list is full") {
		t.Fatalf("a mask past the limit gave %v, want word that the list is full", err)
	}
}

func TestANoticeGoesOutAsANoticeAndAPrivateOneStaysInTheServerBuffer(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	loud := started.command(t, started.lounge, "/notice #lounge heads up")
	if len(loud.Messages) != 1 || loud.Note != "" {
		t.Fatalf("a notice to the channel gave %+v, want one line and no note", loud)
	}
	if line := loud.Messages[0]; line.Kind != domain.KindNotice || !line.Self || line.Buffer != started.lounge || line.Text != "heads up" {
		t.Fatalf("the notice to the channel is %+v, want your own notice in the channel", line)
	}

	if elsewhere := started.command(t, started.status, "/notice #lounge from the server buffer"); len(elsewhere.Messages) != 1 || elsewhere.Messages[0].Buffer != started.lounge || elsewhere.Note != "" {
		t.Fatalf("a notice to the channel from the server buffer gave %+v, want one line in the channel and no note", elsewhere)
	}

	if ops := started.command(t, started.status, "/notice @#lounge over here"); len(ops.Messages) != 1 || ops.Messages[0].Buffer != started.lounge || ops.Note != "" {
		t.Fatalf("a notice to the ops gave %+v, want one line in the channel and no note", ops)
	}

	started.server.Hold("zeph")
	quiet := started.command(t, started.lounge, "/notice zeph psst")
	if len(quiet.Messages) != 1 || quiet.Note != "The notice is in the server buffer." || quiet.Opened != 0 {
		t.Fatalf("a notice to a person gave %+v, want one line and word of where it is", quiet)
	}
	if line := quiet.Messages[0]; line.Kind != domain.KindNotice || !line.Self || line.Buffer != started.status || line.Text != "zeph: psst" {
		t.Fatalf("the notice to zeph is %+v, want it in the server buffer under zeph's name", line)
	}
	buffers, err := started.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range buffers {
		if buffer.Kind == domain.BufferQuery {
			t.Fatalf("a notice opened the private chat %q", buffer.Name)
		}
	}
	if again := started.command(t, started.status, "/notice zeph again"); again.Note != "" {
		t.Fatalf("a notice from the server buffer added the note %q", again.Note)
	}

	hidden := started.command(t, started.lounge, "/notice NickServ identify hunter2")
	if len(hidden.Messages) != 1 || hidden.Messages[0].Text != "NickServ: identify ••••••" {
		t.Fatalf("a password in a notice was stored as %+v", hidden.Messages)
	}
	if result, err := started.reader.Search(ctx, history.SearchRequest{Text: "hunter2", Limit: 5}); err != nil || len(result.Hits) != 0 {
		t.Fatalf("search for the password found %d lines (%v), want none", len(result.Hits), err)
	}

	_, err = started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: "/notice nobody hi", ClientTag: "nt-5"})
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("a notice to someone who is not there gave %v, want the refusal of the network", err)
	}
}
