package ircconn_test

import (
	"bufio"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// joinWatch is a network that notes how each channel was asked for. It holds
// the answer to a WHO back for a moment and notes any line that comes
// meanwhile, since servers disconnect a client with many lines waiting.
type joinWatch struct {
	joins   []string
	asked   []string
	overlap []string
}

func (w *joinWatch) serve(t *testing.T, conn net.Conn, rooms int, done chan<- struct{}) {
	defer conn.Close()
	lines := make(chan string, 1024)
	go func() {
		defer close(lines)
		for scanner := bufio.NewScanner(conn); scanner.Scan(); {
			select {
			case lines <- scanner.Text():
			case <-t.Context().Done():
				return
			}
		}
	}()
	send := func(line string) { _, _ = fmt.Fprintf(conn, "%s\r\n", line) }
	for line := range lines {
		command, rest, _ := strings.Cut(line, " ")
		switch command {
		case "CAP":
			if strings.HasPrefix(rest, "LS") {
				send(":w CAP * LS :server-time")
			} else if caps, found := strings.CutPrefix(rest, "REQ "); found {
				send(":w CAP * ACK " + caps)
			} else if rest == "END" {
				send(":w 001 silt :Welcome")
				send(":w 005 silt CHANTYPES=# WHOX :are supported by this server")
				send(":w 422 silt :No MOTD")
			}
		case "PING":
			send(":w PONG w " + rest)
		case "JOIN":
			w.joins = append(w.joins, rest)
			names, _, _ := strings.Cut(rest, " ")
			for name := range strings.SplitSeq(names, ",") {
				send(":silt!u@h JOIN " + name)
				send(":w 353 silt = " + name + " :silt")
				send(":w 366 silt " + name + " :End")
			}
		case "WHO":
			select {
			case early := <-lines:
				w.overlap = append(w.overlap, early)
			case <-time.After(5 * time.Millisecond):
			}
			name, _, _ := strings.Cut(rest, " ")
			w.asked = append(w.asked, name)
			send(":w 315 silt " + name + " :End")
			if len(w.asked)+len(w.overlap) >= rooms {
				close(done)
				return
			}
		}
	}
}

func TestManyChannelsAreJoinedWithoutFloodingTheServer(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var channels []ircconn.Channel
	var names []string
	for i := range 45 {
		names = append(names, "#room"+strconv.Itoa(i))
		channels = append(channels, ircconn.Channel{Name: names[i]})
	}
	channels[3].Key = "three"
	channels[4].Key = "four"
	watch, done := &joinWatch{}, make(chan struct{})
	go func() {
		if conn, err := listener.Accept(); err == nil {
			watch.serve(t, conn, len(channels), done)
		}
	}()
	session := ircconn.Start(t.Context(), ircconn.Config{Address: listener.Addr().String(), Nick: "silt", Channels: channels, Timing: fastTiming}, newRecorder())
	defer session.Stop()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("the session did not ask for the people of every channel")
	}
	if len(watch.joins) != 6 || watch.joins[1] != "#room3,#room4,#room5,#room6,#room7,#room8,#room9,#room10,#room11,#room12 three,four" {
		t.Errorf("the channels were joined with %q", watch.joins)
	}
	if len(watch.overlap) != 0 || !slices.Equal(watch.asked, names) {
		t.Errorf("asked for %d channels, and %d lines came before the answer to the last one", len(watch.asked), len(watch.overlap))
	}
}
