package ircconn_test

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func serverLines(t *testing.T, replies []string) []ircconn.Line {
	t.Helper()
	server := startNetwork(t, simnet.Options{MotdReplies: map[string][]string{"scripted.example": replies}})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
	sink.waitFor(t, "ready", lastNick("silt"))
	if err := session.Quote(t.Context(), "MOTD scripted.example"); err != nil {
		t.Fatal(err)
	}
	settleWithNickServ(t, session, sink, 0)
	return chatLines(sink, func(line ircconn.Line) bool { return line.Nick == "sim.blabbrr.test" })
}

func TestARefusedCommandShowsWhatTheServerSaid(t *testing.T) {
	type shown struct {
		kind domain.MessageKind
		text string
	}
	rows := []struct {
		name, reply string
		want        shown
	}{
		{"a command and a reason", "400 silt NICK :That nick is held for you", shown{domain.KindError, "NICK: That nick is held for you"}},
		{"an unknown command", "421 silt XTEST :Unknown command", shown{domain.KindError, "XTEST: Unknown command"}},
		{"missing parameters", "461 silt ISON :Need more parameters", shown{domain.KindError, "ISON: Need more parameters"}},
		{"a reason alone", "481 silt :Only operators may do that", shown{domain.KindError, "Only operators may do that"}},
		{"a one-word reason", "400 silt NICK :Restricted", shown{domain.KindError, "NICK: Restricted"}},
		{"a reason without the usual command", "421 silt :Never heard of it", shown{domain.KindError, "Never heard of it"}},
		{"a person and a channel", "441 silt mira #lounge :They are elsewhere", shown{domain.KindError, "mira #lounge: They are elsewhere"}},
		{"a command where none is usual", "451 silt WHO :Register first", shown{domain.KindError, "WHO: Register first"}},
		{"no text", "400 silt NICK", shown{domain.KindError, "NICK: The server could not process the command."}},
		{"no text for a person and a channel", "443 silt mira #lounge", shown{domain.KindError, "mira #lounge: That user is already in the channel."}},
		{"a blank text", "461 silt ISON :\x02 \x02", shown{domain.KindError, "ISON: Not enough parameters."}},
		{"nothing but the nick", "481 silt", shown{domain.KindError, "Permission denied. IRC operator privileges required."}},
		{"arguments sent back", "400 silt IDENTIFY hunter2 :Not now", shown{domain.KindError, "IDENTIFY: Not now"}},
		{"an argument where no name belongs", "464 silt hunter2 :Wrong password", shown{domain.KindError, "Wrong password"}},
		{"an argument behind a tab", "421 silt IDENTIFY\thunter2 :Unknown command", shown{domain.KindError, "IDENTIFY: Unknown command"}},
		{"an argument behind a tab in a failure", "FAIL IDENTIFY\thunter2 UNKNOWN_COMMAND :Never heard of it", shown{domain.KindError, "IDENTIFY: Never heard of it (UNKNOWN_COMMAND)"}},
		{"a one-word reason where a name is rare", "501 silt :Denied", shown{domain.KindError, "Denied"}},
		{"an unknown user mode", "501 silt x :is not a user mode here", shown{domain.KindError, "x: is not a user mode here"}},
		{"a star as a mode", "472 silt * :is an unknown mode", shown{domain.KindError, "*: is an unknown mode"}},
		{"a star for no command", "400 silt * :Something went wrong", shown{domain.KindError, "Something went wrong"}},
		{"a failure", "FAIL JOIN ACCOUNT_REQUIRED #lounge :Sign in to join", shown{domain.KindError, "JOIN: Sign in to join (ACCOUNT_REQUIRED)"}},
		{"a failure with arguments sent back", "FAIL REGISTER WEAK_PASSWORD silt hunter2 :Pick a longer one", shown{domain.KindError, "REGISTER: Pick a longer one (WEAK_PASSWORD)"}},
		{"a failure without a description", "FAIL JOIN ACCOUNT_REQUIRED :", shown{domain.KindError, "JOIN: ACCOUNT_REQUIRED"}},
		{"a failure outside any command", "FAIL * INVALID_UTF8 :Send UTF-8", shown{domain.KindError, "Send UTF-8 (INVALID_UTF8)"}},
		{"a failure without a code", "FAIL JOIN * :Not now", shown{domain.KindError, "JOIN: Not now"}},
		{"a warning", "WARN REHASH CERTS_EXPIRED :The certificate has expired", shown{domain.KindNotice, "REHASH: The certificate has expired (CERTS_EXPIRED)"}},
		{"a note", "NOTE OPER REHASHING :Reading the configuration", shown{domain.KindNotice, "OPER: Reading the configuration (REHASHING)"}},
	}
	replies := []string{"@label=other :sim.blabbrr.test 400 silt NICK :An answer to something blabbrr asked"}
	for _, row := range rows {
		replies = append(replies, ":sim.blabbrr.test "+row.reply)
	}
	lines := serverLines(t, replies)
	if len(lines) != len(rows) {
		t.Fatalf("%d replies gave %d lines: %+v", len(rows), len(lines), lines)
	}
	for index, row := range rows {
		line := lines[index]
		if got := (shown{line.Kind, line.Text}); got != row.want || line.Target != "" || !line.Quiet || line.Style != nil {
			t.Errorf("%s: %q gave %+v, want the plain quiet line %+v in the server conversation", row.name, row.reply, line, row.want)
		}
	}
}

func TestARefusalKeepsItsLookAndHasALimit(t *testing.T) {
	const limit = 512
	long := strings.Repeat("é", 2*limit)
	lines := serverLines(t, []string{
		":sim.blabbrr.test 400 silt \x0304NICK :Held for \x02mira\x02 now",
		":sim.blabbrr.test 400 silt NICK :Held for \x02" + long + "\x02 now",
		":sim.blabbrr.test FAIL NICK HELD :" + long,
		":sim.blabbrr.test FAIL NICK HELD :Held for \x02mira",
	})
	if len(lines) != 4 {
		t.Fatalf("four refusals gave %+v", lines)
	}
	if want := []domain.Span{{Text: "NICK: Held for "}, {Text: "mira", Bold: true}, {Text: " now"}}; lines[0].Text != "NICK: Held for mira now" || !slices.Equal(lines[0].Style, want) {
		t.Errorf("a styled reason gave %q %+v, want %+v", lines[0].Text, lines[0].Style, want)
	}
	start := "NICK: Held for "
	cut := strings.Repeat("é", limit-len(start)-1) + "…"
	if want := []domain.Span{{Text: start}, {Text: cut, Bold: true}}; lines[1].Text != start+cut || !slices.Equal(lines[1].Style, want) {
		t.Errorf("a long styled reason gave %q %+v, want it cut inside the bold part", lines[1].Text, lines[1].Style)
	}
	if text := lines[2].Text; utf8.RuneCountInString(text) != limit || !strings.HasPrefix(text, "NICK: é") || !strings.HasSuffix(text, "é…") || lines[2].Style != nil {
		t.Errorf("a long description gave %q, want %d characters", text, limit)
	}
	if want := []domain.Span{{Text: "NICK: Held for "}, {Text: "mira", Bold: true}, {Text: " (HELD)"}}; !slices.Equal(lines[3].Style, want) {
		t.Errorf("a description that ends in bold gave %+v, want %+v", lines[3].Style, want)
	}
}

func TestRawCommandsShowTheirRepliesAndOmitNamesOnRejoin(t *testing.T) {
	script := func(replies ...string) []string {
		for index, reply := range replies {
			replies[index] = ":sim.blabbrr.test " + reply
		}
		return replies
	}
	server := startNetwork(t, simnet.Options{
		Channels: []simnet.ChannelOptions{{Name: "#lounge"}},
		FallbackReplies: map[string][]string{
			"NAMES":  script("353 silt = #lounge :@mira silt", "366 silt #lounge :End of /NAMES list."),
			"LUSERS": script("251 silt :There are 12 users", "265 silt 12 40 :Current local users 12, max 40"),
			"HELP":   script("704 silt index :Commands", "396 silt new.host :is now your displayed host", "705 silt index :JOIN PART", "706 silt index :End of /HELP."),
			"KNOCK":  script("711 silt #attic :Your KNOCK has been delivered."),
			"WHOWAS": script("314 silt mira mira host.example * :Mira", "312 silt mira sim.blabbrr.test :yesterday", "369 silt mira :End of WHOWAS"),
		},
	})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#lounge"}}})
	sink.waitFor(t, "ready", lastNick("silt"))
	settleWithNickServ(t, session, sink, 0)
	for _, line := range []string{"names #lounge", "LUSERS", "KNOCK #attic", "HELP", "WHOWAS mira", "JOIN #garden"} {
		if err := session.Quote(t.Context(), line); err != nil {
			t.Fatal(err)
		}
	}
	settleWithNickServ(t, session, sink, 1)
	if err := session.Quote(t.Context(), "PART #lounge"); err != nil {
		t.Fatal(err)
	}
	if err := session.Quote(t.Context(), "JOIN #lounge"); err != nil {
		t.Fatal(err)
	}
	settleWithNickServ(t, session, sink, 2)
	var got []string
	for _, line := range chatLines(sink, func(line ircconn.Line) bool { return line.Nick == "sim.blabbrr.test" }) {
		if line.Kind != domain.KindNotice || !line.Quiet || line.Target != "" {
			t.Errorf("a reply became %+v, want a quiet notice in the server buffer", line)
		}
		got = append(got, line.Text)
	}
	want := []string{
		"= #lounge @mira silt", "#lounge End of /NAMES list.",
		"There are 12 users", "12 40 Current local users 12, max 40",
		"#attic Your KNOCK has been delivered.",
		"index Commands", "index JOIN PART", "index End of /HELP.",
		"mira mira host.example * Mira", "mira sim.blabbrr.test yesterday", "mira End of WHOWAS",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the replies show as\n%q\nwant\n%q", got, want)
	}
}

func TestARawModeQueryLeavesOutTheChannelKey(t *testing.T) {
	const key = "dummy-channel-key"
	server := startNetwork(t, simnet.Options{Channels: []simnet.ChannelOptions{{Name: "#open"}, {Name: "#keyed", Key: key}}})
	session, sink := startSession(t, server, ircconn.Config{Nick: "silt", Channels: []ircconn.Channel{{Name: "#open"}, {Name: "#keyed", Key: key}}})
	sink.waitFor(t, "ready", lastNick("silt"))
	settleWithNickServ(t, session, sink, 0)
	for _, line := range []string{"MODE #keyed", "mode #open"} {
		if err := session.Quote(t.Context(), line); err != nil {
			t.Fatal(err)
		}
	}
	settleWithNickServ(t, session, sink, 1)
	if leaked := chatLines(sink, func(line ircconn.Line) bool { return strings.Contains(line.Text, key) }); len(leaked) > 0 {
		t.Errorf("the channel key shows in %+v", leaked)
	}
	shown := chatLines(sink, func(line ircconn.Line) bool { return line.Quiet && strings.HasPrefix(line.Text, "#open +") })
	if len(shown) != 1 {
		t.Errorf("the modes of a channel without a key show %d times, want once", len(shown))
	}
}

func TestARefusedRawCommandShowsOnce(t *testing.T) {
	for _, each := range []struct{ line, code, name, reason string }{
		{"NAMES #attic", "403", "#attic", "No such channel"},
		{"WHOWAS mira", "401", "mira", "No such nick/channel"},
		{"WHOWAS mira", "406", "mira", "There was no such nickname"},
		{"KNOCK #attic", "473", "#attic", "Cannot join channel (+i)"},
		{"KNOCK #attic", "480", "#attic", "The channel is open"},
		{"SANICK mira", "437", "mira", "Nick/channel is temporarily unavailable"},
		{"HELP attic", "524", "attic", "Help not found"},
	} {
		t.Run(each.line+" "+each.code, func(t *testing.T) {
			command, _, _ := strings.Cut(each.line, " ")
			server := startNetwork(t, simnet.Options{FallbackReplies: map[string][]string{
				command: {":sim.blabbrr.test " + each.code + " silt " + each.name + " :" + each.reason},
			}})
			session, sink := startSession(t, server, ircconn.Config{Nick: "silt"})
			sink.waitFor(t, "ready", lastNick("silt"))
			if err := session.Quote(t.Context(), each.line); err != nil {
				t.Fatal(err)
			}
			settleWithNickServ(t, session, sink, 0)
			if shown := chatLines(sink, func(line ircconn.Line) bool { return strings.Contains(line.Text, each.reason) }); len(shown) != 1 {
				t.Errorf("the refusal shows as %+v, want one line", shown)
			}
		})
	}
}

func TestARawCommandShowsOnlyItsOwnAnswerWhileAChannelFills(t *testing.T) {
	const names, ends = "= #announce tester mira", "#announce End of /NAMES list."
	const people, listed = "#announce m host server mira H 0 m", "#announce End of /WHO list."
	for _, each := range []struct {
		name     string
		heldFrom string
		typed    []string
		want     []string
	}{
		{"names before the join arrives", "JOIN", []string{"NAMES #announce"}, []string{names, ends}},
		{"names and who before the join arrives", "JOIN", []string{"NAMES #announce", "WHO #announce"}, []string{names, ends, people, listed}},
		{"who while the accounts arrive", "WHO", []string{"WHO #announce"}, []string{people, listed}},
		{"who for a person while the accounts arrive", "WHO", []string{"WHO mira"}, []string{people, "mira End of /WHO list."}},
		{"a refusal while the accounts arrive", "WHO", []string{"KNOCK #announce"}, []string{"#announce Too many knocks"}},
		{"names and who for a channel whose accounts wait their turn", "WHO", []string{"WHO #attic", "NAMES #attic", "WHO #announce"}, []string{"#attic m host server mira H 0 m", "#attic End of /WHO list.", "= #attic tester mira", "#attic End of /NAMES list.", people, listed}},
		{"nicks and accounts while the accounts arrive", "WHO", []string{"WHO #announce %na"}, []string{"mira 0", listed}},
		{"nicks and accounts of two channels whose accounts wait their turn", "WHO", []string{"WHO #attic %na", "WHO #announce %nafh", "WHO #attic"}, []string{"mira 0", "#attic End of /WHO list.", "host mira H 0", listed, "#attic m host server mira H 0 m", "#attic End of /WHO list."}},
		{"nicks and accounts once the channel is full", "", []string{"WHO #announce %na"}, []string{"mira 0", listed}},
		{"names and who once the channel is full", "", []string{"NAMES #announce", "WHO #announce"}, []string{names, ends, people, listed}},
	} {
		t.Run(each.name, func(t *testing.T) {
			var held strings.Builder
			holding, asked, fences, accounts := false, false, 0, 0
			reached := make(chan struct{})
			numeric := func(code, rest string) string { return ":server " + code + " tester " + rest + "\r\n" }
			session, sink := refusingSession(t, func(line string, _ int) string {
				verb, rest, _ := strings.Cut(line, " ")
				room, _, _ := strings.Cut(rest, " ")
				if verb == each.heldFrom && !holding && fences == 0 {
					holding = true
					close(reached)
				}
				switch {
				case verb == "JOIN":
					for _, room := range []string{"#announce", "#attic"} {
						held.WriteString(":tester!t@host JOIN " + room + "\r\n" + numeric("353", "= "+room+" :tester mira") + numeric("366", room+" :End of /NAMES list."))
					}
				case verb == "NAMES":
					held.WriteString(numeric("353", "= "+room+" :tester mira") + numeric("366", room+" :End of /NAMES list."))
				case strings.HasSuffix(line, ",152"):
					accounts++
					held.WriteString(numeric("354", "152 "+room+" mira :0") + numeric("315", room+" :End of /WHO list."))
				case strings.HasSuffix(line, " %na"):
					held.WriteString(numeric("354", "mira :0") + numeric("315", room+" :End of /WHO list."))
				case strings.HasSuffix(line, " %nafh"):
					held.WriteString(numeric("354", "host mira H :0") + numeric("315", room+" :End of /WHO list."))
				case verb == "WHO":
					found := room
					if room == "mira" {
						found = "#announce"
					}
					held.WriteString(numeric("352", found+" m host server mira H :0 m") + numeric("315", room+" :End of /WHO list."))
				case verb == "KNOCK":
					held.WriteString(numeric("712", "#announce :Too many knocks"))
				case strings.Contains(line, "blabbrr-"):
					fences++
					holding = holding && fences < len(each.typed)
					held.WriteString(pong(line))
				case verb == "PRIVMSG":
					asked = true
				default:
					held.WriteString(pong(line))
				}
				if asked && accounts == 2 {
					asked = false
					held.WriteString(marker("answered"))
				}
				if holding {
					return ""
				}
				defer held.Reset()
				return held.String()
			})
			if each.heldFrom == "" {
				sink.waitFor(t, "ready", lastNick("tester"))
			} else {
				select {
				case <-reached:
				case <-time.After(5 * time.Second):
					t.Fatal("the session never sent " + each.heldFrom)
				}
			}
			for _, line := range append(slices.Clone(each.typed), "PRIVMSG Peer :done") {
				if err := session.Quote(t.Context(), line); err != nil {
					t.Fatal(err)
				}
			}
			sink.waitFor(t, "the answer", hasLine(func(line ircconn.Line) bool { return line.Text == "answered" }))
			var got []string
			for _, line := range chatLines(sink, func(line ircconn.Line) bool { return line.Quiet && line.Nick == "server" }) {
				got = append(got, line.Text)
			}
			if !slices.Equal(got, each.want) {
				t.Errorf("the chat shows\n%q\nwant\n%q", got, each.want)
			}
		})
	}
}

func TestARawWhoLeavesOutTheAnswerToAnAttachedClient(t *testing.T) {
	var held strings.Builder
	fences := 0
	numeric := func(code, rest string) string { return ":server " + code + " tester " + rest + "\r\n" }
	session, sink := refusingSession(t, func(line string, _ int) string {
		switch {
		case strings.HasPrefix(line, "JOIN"):
			return ":tester!t@host JOIN #announce\r\n" + numeric("366", "#announce :End of /NAMES list.")
		case strings.HasSuffix(line, ",152"):
			return numeric("315", "#announce :End of /WHO list.")
		case line == "WHO #attic %na":
			held.WriteString(numeric("354", "zeph :0") + numeric("315", "#attic :End of /WHO list."))
		case line == "WHO #announce %na":
			held.WriteString(numeric("354", "mira :0") + numeric("315", "#announce :End of /WHO list."))
		case strings.HasPrefix(line, "PRIVMSG"):
			return marker("answered")
		default:
			held.WriteString(pong(line))
		}
		if strings.Contains(line, "blabbrr-") {
			fences++
		}
		if fences == 1 || strings.HasPrefix(line, "WHO") {
			return ""
		}
		defer held.Reset()
		return held.String()
	})
	sink.waitFor(t, "ready", lastNick("tester"))
	attached := &replies{}
	done, err := session.Passthrough(t.Context(), "WHO #attic %na", attached.take)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"WHO #announce %na", "PRIVMSG Peer :done"} {
		if err := session.Quote(t.Context(), line); err != nil {
			t.Fatal(err)
		}
	}
	sink.waitFor(t, "the answer", hasLine(func(line ircconn.Line) bool { return line.Text == "answered" }))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the attached client's request never finished")
	}
	var got []string
	for _, line := range chatLines(sink, func(line ircconn.Line) bool { return line.Quiet && line.Nick == "server" }) {
		got = append(got, line.Text)
	}
	if want := []string{"mira 0", "#announce End of /WHO list."}; !slices.Equal(got, want) {
		t.Errorf("the chat shows %q, want %q", got, want)
	}
	if commands := attached.commands(); !slices.Equal(commands, []string{"315"}) {
		t.Errorf("the attached client got %v, want the end of its list as before", commands)
	}
}

func TestARawCommandShowsItsAnswerWhenABouncerAnswersThePingFirst(t *testing.T) {
	const people, listed = "#other m host server mira H 0 m", "#other End of /WHO list."
	for _, each := range []struct {
		name    string
		typed   []string
		replies []string
		want    []string
	}{
		{"names", []string{"NAMES #other"}, []string{"353 tester = #other :tester mira", "366 tester #other :End of /NAMES list."}, []string{"= #other tester mira", "#other End of /NAMES list."}},
		{"two channel lists", []string{"NAMES #other,#Third"}, []string{
			"353 tester = #third :mira", "366 tester #third :End of /NAMES list.",
			"353 tester = #elsewhere :jo", "366 tester #elsewhere :End of /NAMES list.",
			"353 tester = #other :zeph", "366 tester #other :End of /NAMES list.",
		}, []string{"= #third mira", "#third End of /NAMES list.", "= #other zeph", "#other End of /NAMES list."}},
		{"only the first list", []string{"NAMES #other,#third"}, []string{
			"353 tester = #other :zeph", "366 tester #other :End of /NAMES list.",
		}, []string{"= #other zeph", "#other End of /NAMES list."}},
		{"who", []string{"WHO #other"}, []string{"352 tester #other m host server mira H :0 m", "315 tester #other :End of /WHO list."}, []string{people, listed}},
		{"who while joining the same channel", []string{"WHO #announce"}, []string{
			"352 tester #announce m host server mira H :0 m", "315 tester #announce :End of /WHO list.",
		}, []string{"#announce m host server mira H 0 m", "#announce End of /WHO list."}},
		{"nicks and accounts", []string{"WHO #other %na"}, []string{"354 tester mira :0", "315 tester #other :End of /WHO list."}, []string{"mira 0", listed}},
		{"who with a mask", []string{"WHO mira*"}, []string{"352 tester #other m host server mira H :0 m", "315 tester mira* :End of /WHO list."}, []string{people, "mira* End of /WHO list."}},
		{"nicks and accounts with a mask", []string{"WHO mira* %na"}, []string{"354 tester mira :0", "315 tester mira* :End of /WHO list."}, []string{"mira 0", "mira* End of /WHO list."}},
		{"two commands answered in the other order", []string{"WHO #other", "NAMES #other"}, []string{"353 tester = #other :tester mira", "366 tester #other :End of /NAMES list.", "352 tester #other m host server mira H :0 m", "315 tester #other :End of /WHO list."}, []string{"= #other tester mira", "#other End of /NAMES list.", people, listed}},
		{"whowas", []string{"WHOWAS mira"}, []string{"314 tester mira m host * :Mira", "312 tester mira server :yesterday", "369 tester mira :End of WHOWAS"}, []string{"mira m host * Mira", "mira server yesterday", "mira End of WHOWAS"}},
		{"channel modes", []string{"MODE #other"}, []string{
			"324 tester #elsewhere +nt", "324 tester #other +Cnt", "324 tester #other +m",
		}, []string{"#other +Cnt"}},
		{"channel modes with a key", []string{"MODE #other"}, []string{
			"324 tester #other +knt private", "324 tester #other +m",
		}, nil},
		{"a ban list", []string{"MODE #other +b"}, []string{"367 tester #other bad!*@* mira 1700000000", "368 tester #other :End of channel ban list"}, []string{"#other bad!*@* mira 1700000000", "#other End of channel ban list"}},
		{"bans and exceptions", []string{"MODE #other +be"}, []string{
			"367 tester #other *!*@host mira 1700000000", "368 tester #other :End of channel ban list",
			"348 tester #other zeph!*@host mira 1700000001", "349 tester #other :End of channel exception list",
		}, []string{
			"#other *!*@host mira 1700000000", "#other End of channel ban list",
			"#other zeph!*@host mira 1700000001", "#other End of channel exception list",
		}},
		{"counts", []string{"LUSERS"}, []string{"251 tester :There are 12 users", "266 tester 12 40 :Current global users 12, max 40"}, []string{"There are 12 users", "12 40 Current global users 12, max 40"}},
		{"help among replies to nothing typed", []string{"HELP"}, []string{"305 tester :You are no longer marked as away", "704 tester start :Help System", "396 tester new.host :is now your displayed host", "705 tester start :JOIN PART", "324 tester #other +k dummy-channel-key", "706 tester start :End of /HELP.", "705 tester start :Stray", "305 tester :You are no longer marked as away"}, []string{"start Help System", "start JOIN PART", "start End of /HELP."}},
		{"help and names", []string{"HELP join", "NAMES #other"}, []string{"353 tester = #other :tester mira", "366 tester #other :End of /NAMES list.", "704 tester join :JOIN <channel>", "706 tester join :End of /HELP."}, []string{"= #other tester mira", "#other End of /NAMES list.", "join JOIN <channel>", "join End of /HELP."}},
		{"an invitation, then one nobody typed", []string{"INVITE mira #other"}, []string{"341 tester mira #other", "341 tester mira #other"}, []string{"mira #other"}},
		{"invitations waiting for you", []string{"INVITE"}, []string{"336 tester #vault", "337 tester :End of INVITE list", "336 tester #vault", "341 tester mira #other"}, []string{"#vault", "End of INVITE list"}},
		{"an address, then one nobody asked for", []string{"USERHOST mira"}, []string{"302 tester :mira=+m@host", "302 tester :mira=+m@host"}, []string{"mira=+m@host"}},
		{"a knock among replies to nothing typed", []string{"KNOCK #attic"}, []string{"396 tester new.host :is now your displayed host", "324 tester #attic +ik dummy-channel-key", "710 tester #other zeph!z@host :has asked for an invite.", "711 tester #attic :Your KNOCK has been delivered.", "711 tester #attic :Your KNOCK has been delivered.", "305 tester :You are no longer marked as away"}, []string{"#attic Your KNOCK has been delivered."}},
		{"a knock too soon", []string{"KNOCK #attic"}, []string{"712 tester #attic :Too many KNOCKs (user).", "711 tester #attic :Your KNOCK has been delivered."}, []string{"#attic Too many KNOCKs (user)."}},
		{"a knock on an open channel", []string{"KNOCK #attic"}, []string{"713 tester #attic :Channel is open.", "711 tester #attic :Your KNOCK has been delivered."}, []string{"#attic Channel is open."}},
		{"a knock where knocks are off", []string{"KNOCK #attic"}, []string{"715 tester :KNOCKs are disabled.", "711 tester #attic :Your KNOCK has been delivered."}, []string{"KNOCKs are disabled."}},
		{"a refused knock", []string{"KNOCK #attic"}, []string{"480 tester #attic :Cannot knock on channel", "711 tester #attic :Your KNOCK has been delivered."}, []string{"#attic: Cannot knock on channel"}},
		{"a refusal with the channel only in the reason", []string{"KNOCK #attic :please"}, []string{"480 tester :Can't KNOCK on #attic, +K is set.", "711 tester #attic :Your KNOCK has been delivered."}, []string{"Can't KNOCK on #attic, +K is set."}},
		{"no such help", []string{"HELP attic"}, []string{"524 tester attic :Help not found", "705 tester attic :Stray"}, []string{"attic Help not found"}},
		{"a refusal, then names nobody asked for", []string{"NAMES #other"}, []string{"403 tester #other :No such channel"}, []string{"#other: No such channel"}},
	} {
		t.Run(each.name, func(t *testing.T) {
			fences, accounts, asked := 0, false, false
			reached := make(chan struct{})
			session, sink := refusingSession(t, func(line string, _ int) string {
				var reply strings.Builder
				switch {
				case strings.HasPrefix(line, "JOIN"):
					close(reached)
				case strings.Contains(line, "blabbrr-"):
					fences++
					reply.WriteString(pong(line))
					if fences == len(each.typed) {
						reply.WriteString(":tester!t@host JOIN #announce\r\n:server 353 tester = #announce :tester mira\r\n:server 366 tester #announce :End of /NAMES list.\r\n")
					}
				case strings.HasSuffix(line, ",152"):
					accounts = true
					reply.WriteString(":server 354 tester 152 #announce mira :0\r\n:server 315 tester #announce :End of /WHO list.\r\n")
				case strings.HasPrefix(line, "PRIVMSG"):
					asked = true
				default:
					reply.WriteString(pong(line))
				}
				if asked && accounts {
					asked = false
					for _, answer := range each.replies {
						reply.WriteString(":server " + answer + "\r\n")
					}
					reply.WriteString(":server 353 tester = #other :tester mira\r\n:server 366 tester #other :End of /NAMES list.\r\n:server 315 tester #other :End of /WHO list.\r\n" + marker("answered"))
				}
				return reply.String()
			})
			select {
			case <-reached:
			case <-time.After(5 * time.Second):
				t.Fatal("the session never joined")
			}
			for _, line := range append(slices.Clone(each.typed), "PRIVMSG Peer :done") {
				if err := session.Quote(t.Context(), line); err != nil {
					t.Fatal(err)
				}
			}
			sink.waitFor(t, "the answer", hasLine(func(line ircconn.Line) bool { return line.Text == "answered" }))
			var got []string
			for _, line := range chatLines(sink, func(line ircconn.Line) bool {
				return line.Nick == "server" || line.Kind == domain.KindError
			}) {
				if line.Target != "" {
					got = append(got, line.Target+": "+line.Text)
				} else {
					got = append(got, line.Text)
				}
			}
			if !slices.Equal(got, each.want) {
				t.Errorf("the chat shows\n%q\nwant\n%q", got, each.want)
			}
		})
	}
}
