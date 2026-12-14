package simnet

import (
	"bufio"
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
