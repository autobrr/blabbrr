package ircconn

import "testing"

func TestHeldReceiptsWaitAsLongAsSojuStillRepeatsTheMessage(t *testing.T) {
	r := newReceipts()
	ready := func(chat string, saved bool) bool {
		return r.ready(delivered{chat: chat, said: utterance{text: "said"}}, saved)
	}
	ready("quiet", false)
	for range 2 * sojuRepeats {
		if !ready("busy", true) {
			t.Fatal("a failure in one chat held back another chat")
		}
	}
	for range 3 {
		for range sojuRepeats - 1 {
			if ready("quiet", true) {
				t.Fatal("confirmed a message past one that soju would still repeat")
			}
		}
		ready("quiet", false)
	}
	if kept := len(r.held["quiet"].said); kept != sojuRepeats {
		t.Fatalf("remembers %d messages", kept)
	}
	if r.ready(delivered{}, true) {
		t.Fatal("confirmed an unknown message while a chat was held")
	}
	for range sojuRepeats - 1 {
		ready("quiet", true)
	}
	if !ready("quiet", true) || len(r.held) != 0 {
		t.Fatal("still waits for a message that soju no longer repeats")
	}
}

func TestReceiptsOfOneChatShareItsName(t *testing.T) {
	s := &Session{}
	s.conn = s.newConnection(t.Context())
	for _, same := range [][2]string{{"&local", "&local"}, {"+open", "+open"}, {"#chat", "~#Chat"}, {"&local", "@&local"}} {
		one := s.chatOf(utterance{nick: "alice", target: same[0]})
		if two := s.chatOf(utterance{nick: "bob", target: same[1]}); one != two {
			t.Errorf("%q is %q and %q is %q", same[0], one, same[1], two)
		}
	}
	if s.chatOf(utterance{nick: "alice", target: "silt"}) == s.chatOf(utterance{nick: "bob", target: "silt"}) {
		t.Error("two private chats share a name")
	}
}
