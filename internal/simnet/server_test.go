package simnet

import (
	"bufio"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestADroppedConnectionGivesUpItsNickAtOnce(t *testing.T) {
	server, err := Listen(t.Context(), "127.0.0.1:0", Options{Channels: []ChannelOptions{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("NICK silt\r\nUSER silt 0 * :silt\r\nJOIN #lounge\r\n")); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(conn)
	for joined := false; !joined; joined = strings.Contains(lines.Text(), " JOIN ") {
		if !lines.Scan() {
			t.Fatalf("the connection ended before the join: %v", lines.Err())
		}
	}
	if members := server.Members("#lounge"); !slices.Contains(members, "silt") {
		t.Fatalf("#lounge holds %v, want silt in it", members)
	}
	server.DropConnections()
	if members := server.Members("#lounge"); slices.Contains(members, "silt") {
		t.Fatalf("right after the connections dropped #lounge still holds %v, so a quick reconnect would find the nick taken", members)
	}
}

type afterAccept struct {
	net.Listener
	run func()
}

func (l afterAccept) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		l.run()
	}
	return conn, err
}

func TestClosingEndsAConnectionThatWasJustAccepted(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{clients: make(map[*client]struct{})}
	server.listener = afterAccept{Listener: listener, run: server.Close}
	t.Cleanup(server.Close)
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	server.accept()
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("the connection outlived the server: got %v, want %v", err, io.EOF)
	}
}

func TestAccountAwayAndHostNoticesReachClientsThatShareAChannelAndAskedForThem(t *testing.T) {
	server, err := Listen(t.Context(), "127.0.0.1:0", Options{Channels: []ChannelOptions{{Name: "#lounge"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	connect := func(nick string, caps string) (net.Conn, *bufio.Scanner) {
		t.Helper()
		conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.Addr())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		hello := "NICK " + nick + "\r\nUSER " + nick + " 0 * :" + nick + " in person\r\nJOIN #lounge\r\n"
		if caps != "" {
			hello = "CAP REQ :" + caps + "\r\nCAP END\r\n" + hello
		}
		if _, err := conn.Write([]byte(hello)); err != nil {
			t.Fatal(err)
		}
		return conn, bufio.NewScanner(conn)
	}
	// until reads up to the line that ends with suffix and returns the
	// lines before it that come from a person.
	until := func(lines *bufio.Scanner, suffix string) []string {
		t.Helper()
		var seen []string
		for lines.Scan() {
			line := lines.Text()
			if strings.HasSuffix(line, suffix) {
				return seen
			}
			if strings.Contains(strings.SplitN(line, " ", 2)[0], "!") {
				seen = append(seen, line)
			}
		}
		t.Fatalf("the connection ended before %q: %v", suffix, lines.Err())
		return nil
	}
	// The first client is in the channel before the second joins, so it
	// sees that JOIN.
	_, asked := connect("silt", "extended-join account-notify away-notify chghost")
	until(asked, " 366 silt #lounge :End of /NAMES list")
	muted, plain := connect("mute", "")
	until(asked, ":mute!mute@mute.sim JOIN #lounge * :mute in person")

	server.SetRealname("zeph", "Zeph of Simnet")
	server.SignIn("zeph", "zephacct")
	server.Join("zeph", "#lounge")
	server.Join("loner", "#elsewhere")
	server.AccountNotify("zeph", "other")
	server.AccountNotify("zeph", "")
	server.AwayNotify("zeph", "lunch")
	server.ChangeHost("zeph", "z", "cloak.example")
	server.AccountNotify("loner", "loneracct")
	server.ChangeHost("loner", "l", "far.example")
	server.Say("zeph", "#lounge", "done")

	want := []string{
		":zeph!zeph@zeph.sim JOIN #lounge zephacct :Zeph of Simnet",
		":zeph!zeph@zeph.sim ACCOUNT other",
		":zeph!zeph@zeph.sim ACCOUNT *",
		":zeph!zeph@zeph.sim AWAY lunch",
		":zeph!zeph@zeph.sim CHGHOST z cloak.example",
	}
	if got := until(asked, ":zeph!z@cloak.example PRIVMSG #lounge done"); !slices.Equal(got, want) {
		t.Fatalf("the client that asked got %q, want %q", got, want)
	}
	if got, want := until(plain, ":zeph!z@cloak.example PRIVMSG #lounge done"), []string{":mute!mute@mute.sim JOIN #lounge", ":zeph!zeph@zeph.sim JOIN #lounge"}; !slices.Equal(got, want) {
		t.Fatalf("the client that asked for nothing got %q, want %q", got, want)
	}

	// A changed host follows a nick change and ends with the connection.
	server.ChangeHost("mute", "m", "veil.example")
	if _, err := muted.Write([]byte("NICK hush\r\nPRIVMSG #lounge :renamed\r\n")); err != nil {
		t.Fatal(err)
	}
	if got, want := until(asked, ":hush!m@veil.example PRIVMSG #lounge renamed"), []string{":mute!mute@mute.sim CHGHOST m veil.example", ":mute!m@veil.example NICK hush"}; !slices.Equal(got, want) {
		t.Fatalf("before the renamed line came %q, want %q", got, want)
	}
	if err := muted.Close(); err != nil {
		t.Fatal(err)
	}
	// The QUIT still comes from the changed host. The nick is free once it
	// is out, and the next connection to take it starts with its own host.
	until(asked, ":hush!m@veil.example QUIT :Connection closed")
	connect("hush", "")
	if got := until(asked, ":hush!hush@hush.sim JOIN #lounge * :hush in person"); got != nil {
		t.Fatalf("before the next connection's JOIN came %q", got)
	}
}

func TestChattersTalkOverAnEmptyChannelList(t *testing.T) {
	for _, channels := range [][]string{nil, {"#lounge [joined]"}, {"#lounge [joined]", "#quiet [joined]"}} {
		upstream := Upstream{Name: "sim", Channels: channels, ChattersOverChannels: func() bool { return true }}
		server, err := Listen(t.Context(), "127.0.0.1:0", Options{Upstreams: []Upstream{upstream}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(server.Close)
		conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.Addr())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write([]byte("NICK silt\r\nUSER silt 0 * :silt\r\nPRIVMSG BouncerServ :channel status -network \"sim\"\r\nPING :done\r\n")); err != nil {
			t.Fatal(err)
		}
		var got []string
		lines := bufio.NewScanner(conn)
		for lines.Scan() && !strings.Contains(lines.Text(), " PONG ") {
			if _, said, ok := strings.Cut(lines.Text(), " PRIVMSG silt :"); ok {
				got = append(got, said)
			}
		}
		want := append(slices.Clone(channels[:max(0, len(channels)-1)]), "message in #away: <fern> over here")
		if !slices.Equal(got, want) {
			t.Errorf("of %q it lists %q, want %q", channels, got, want)
		}
	}
}
