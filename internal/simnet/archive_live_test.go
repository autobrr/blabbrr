package simnet

import (
	"bufio"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

func talkingTo(t *testing.T, server *Server, nick string) (send func(string), hears func(string) string) {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	send = func(line string) {
		t.Helper()
		if _, err := conn.Write([]byte(line + "\r\n")); err != nil {
			t.Fatal(err)
		}
	}
	hears = func(until string) string {
		t.Helper()
		var heard strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("%v before %q", err, until)
			}
			heard.WriteString(line)
			if strings.Contains(line, until) {
				return heard.String()
			}
		}
	}
	send("NICK " + nick + "\r\nUSER " + nick + " 0 * :" + nick)
	hears(" 001 ")
	return send, hears
}

func (s *Server) archived(chat string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var texts []string
	for _, said := range s.liveArchiveLocked().Chats[chat] {
		texts = append(texts, said.Text)
	}
	return texts
}

func TestTheArchiveKeepsNoRefusedMessage(t *testing.T) {
	server, err := Listen(t.Context(), "127.0.0.1:0", Options{Upstreams: []Upstream{{Name: "sim", Nick: "silt", Archive: &Archive{Live: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	server.Hold("wren")
	send, hears := talkingTo(t, server, "silt")
	send("PRIVMSG nobody :refused")
	hears(" 401 ")
	send("PRIVMSG #closed :refused")
	hears(" 404 ")
	send("JOIN #open")
	hears(" 366 ")
	send("PRIVMSG #open :accepted\r\nPRIVMSG wren :accepted\r\nPING done")
	hears("PONG")
	for chat, want := range map[string][]string{"nobody": nil, "#closed": nil, "#open": {"accepted"}, "wren": {"accepted"}} {
		if got := server.archived(chat); !slices.Equal(got, want) {
			t.Errorf("%s keeps %q, want %q", chat, got, want)
		}
	}
}

func TestABlockedNickIsBlockedInAnyCase(t *testing.T) {
	server, err := Listen(t.Context(), "127.0.0.1:0", Options{Upstreams: []Upstream{{Name: "sim", Nick: "silt", Archive: &Archive{Live: true, Blocked: []string{"Rook[1]"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	send, hears := talkingTo(t, server, "silt")
	server.Say("rook{1}", "silt", "blocked")
	server.Say("wren", "silt", "allowed")
	send("PING done")
	if heard := hears("PONG"); strings.Contains(heard, "blocked") || !strings.Contains(heard, "allowed") {
		t.Errorf("heard %q", heard)
	}
	if got := server.archived("rook{1}"); !slices.Equal(got, []string{"blocked"}) {
		t.Errorf("the archive keeps %q", got)
	}
}

func TestOnlyAPersonWhoIsThereCountsAsOnline(t *testing.T) {
	server, err := Listen(t.Context(), "127.0.0.1:0", Options{Upstreams: []Upstream{{Name: "sim", Nick: "silt", Archive: &Archive{Live: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	server.Hold("wren")
	send, hears := talkingTo(t, server, "silt")
	talkingTo(t, server, "silt")
	send("ISON silt wren nobody")
	if heard := hears(" 303 "); !strings.HasSuffix(strings.TrimSpace(heard), ":silt wren") {
		t.Errorf("heard %q", heard)
	}
}
