package ircconn

import "testing"

func TestHeldReceiptsWaitAsLongAsSojuStillRepeatsTheMessage(t *testing.T) {
	r := newReceipts()
	in := func(chat string) delivered { return delivered{chat: chat, said: utterance{text: "said"}} }
	ready := 0
	settle := func(chat string, saved bool) { ready = len(r.settle(in(chat), saved)) }
	settle("#quiet", false)
	for range 2 * sojuRepeats {
		if settle("#busy", true); ready != 1 {
			t.Fatal("a failure in one chat held back another chat")
		}
	}
	for range sojuRepeats - 1 {
		if settle("#quiet", true); ready != 0 {
			t.Fatal("confirmed a message past one that soju would still repeat")
		}
	}
	settle("#quiet", false)
	for range sojuRepeats - 1 {
		if settle("#quiet", true); ready != 0 {
			t.Fatal("a second failure did not start the wait again")
		}
	}
	if len(r.settle(delivered{}, true)) != 0 {
		t.Fatal("confirmed an unknown message while a chat was held")
	}
	if settle("#quiet", true); ready != 2*sojuRepeats-1 {
		t.Fatalf("%d receipts went out at the limit", ready)
	}
}
