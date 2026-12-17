package fish

import (
	"errors"
	"math/big"
	"strings"
	"testing"
)

func exchangeOf(t *testing.T, private string) *Exchange {
	t.Helper()
	raw, err := exchangeBytes(private)
	if err != nil {
		t.Fatalf("private key %q: %v", private, err)
	}
	return &Exchange{private: new(big.Int).SetBytes(raw), public: new(big.Int)}
}

func TestSharedSecretsMatchTheOnesMircFishPublishes(t *testing.T) {
	for _, vector := range []struct{ private, public, secret string }{
		{
			"dt47lJ11aoJz7/6KSa635swQnIC8ySiNSN8J9ndJvW9ALKXhZoHfqIMN/nT0NwnpvtCAL6ENsHwGmr2GpD8V2WUh8afnZ/wkYS+rVx5scgd69Ut2QpopMXI0xlfuvms19ofneamz1Km56xgDKf5VCvaLGHfeerW2hXoGbW/fvRG+Rb42hVFgA",
			"92NDRLzvLlsCQtHP4zxZDKyDONnppkJjIoe5UMxuPyiYEw9iYOq7bMqQnLhXQvxX4DD5wHIZMbEM1RV9CQNJc4eYl/P6iKdMxBSDX4EQg0s4MRBOPKjRIH52PIPJu3iaGae/pIszm4/iWTUpxxovI7AKkOBWGpXjtmLtMyrXt0jh0rwVCDNw",
			"8UNHMGqFKEs9dXC3gzEzHZK76XPZj0n4WwUshoqh99M",
		},
		{
			"a+test+private+key+to+generate+shared+secret+beginning+with+more+than+one+zero+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/",
			"a+test+public+key+to+generate+shared+secret+beginning+with+more+than+one+zero+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+/+//ACJe",
			"yRyYs2ZInAoEMw5Se6TEYz4OkPF+ipfmACDjOlWhfT0",
		},
	} {
		got, agreed, err := exchangeOf(t, vector.private).Secret(vector.public)
		if err != nil {
			t.Fatal(err)
		}
		if got != vector.secret {
			t.Errorf("secret = %q, want %q", got, vector.secret)
		}
		if agreed {
			t.Errorf("this secret starts with a zero byte, which other clients hash differently")
		}
	}
}

func TestAnAnswerIsDrawnSoThatEveryClientDerivesTheSameKey(t *testing.T) {
	for range 4 {
		asking, err := NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		answering, theirs, err := Answer(asking.Public())
		if err != nil {
			t.Fatal(err)
		}
		ours, agreed, err := asking.Secret(answering.Public())
		if err != nil {
			t.Fatal(err)
		}
		if ours != theirs || !agreed {
			t.Fatalf("secrets %q and %q, agreed %v", ours, theirs, agreed)
		}
	}
	if _, _, err := Answer("!!!!"); !errors.Is(err, ErrPeerKey) {
		t.Errorf("an unusable offer should be refused, err %v", err)
	}
}

func TestAnOfferNeverReplacesAKeySomeoneChose(t *testing.T) {
	offer, answer := Handshake{Public: "mmm"}, Handshake{Public: "mmm", Answer: true}
	for _, check := range []struct {
		shake   Handshake
		held    Standing
		offered string
		want    Move
	}{
		{offer, NoKey, "", Reply},
		{offer, ExchangedKey, "", Reply},
		{offer, ChosenKey, "", Decline},
		{answer, NoKey, "aaa", Finish},
		{answer, ChosenKey, "zzz", Finish},
		{answer, NoKey, "", Ignore},
		{answer, ExchangedKey, "", Ignore},
		{offer, NoKey, "aaa", Hold},
		{offer, ChosenKey, "aaa", Hold},
		{offer, ExchangedKey, "mmm", Hold},
		{offer, NoKey, "zzz", Yield},
		{offer, ChosenKey, "zzz", Yield},
	} {
		if got := check.shake.Move(check.held, check.offered); got != check.want {
			t.Errorf("%+v with standing %d, own offer %q: move %d, want %d", check.shake, check.held, check.offered, got, check.want)
		}
	}
}

func TestTwoOffersThatCrossLeaveExactlyOneSideToAnswer(t *testing.T) {
	for range 8 {
		ours, err := NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		theirs, err := NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		here := Handshake{Public: theirs.Public()}.Move(NoKey, ours.Public())
		there := Handshake{Public: ours.Public()}.Move(ChosenKey, theirs.Public())
		if (here != Hold || there != Yield) && (here != Yield || there != Hold) {
			t.Fatalf("the two sides chose %d and %d, want one to wait and one to answer", here, there)
		}
	}
}

func TestBothSidesOfAnExchangeEndWithTheSameKey(t *testing.T) {
	for range 8 {
		ours, err := NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		theirs, err := NewExchange()
		if err != nil {
			t.Fatal(err)
		}
		if len(ours.Public()) != 181 || !strings.HasSuffix(ours.Public(), "A") {
			t.Fatalf("a public key is 180 characters and an A, got %d: %q", len(ours.Public()), ours.Public())
		}
		mine, _, err := ours.Secret(theirs.Public())
		if err != nil {
			t.Fatal(err)
		}
		yours, _, err := theirs.Secret(ours.Public())
		if err != nil {
			t.Fatal(err)
		}
		if mine != yours || len(mine) != 43 {
			t.Fatalf("secrets differ or are not 43 characters: %q and %q", mine, yours)
		}
		if _, err := New(mine, true); err != nil {
			t.Fatalf("the exchanged secret should work as a key: %v", err)
		}
	}
}

func TestAKeyThatWouldGiveTheSecretAwayIsRefused(t *testing.T) {
	ours, err := NewExchange()
	if err != nil {
		t.Fatal(err)
	}
	number := func(value *big.Int) string { return exchangeText(value.FillBytes(make([]byte, exchangeSize))) }
	for name, peer := range map[string]string{
		"nothing":           "",
		"not base64":        "!!!!",
		"zero":              number(big.NewInt(0)),
		"one":               number(big.NewInt(1)),
		"the prime less 1":  number(exchangeTop),
		"the prime":         number(exchangePrime),
		"longer than prime": exchangeText(make([]byte, exchangeSize+1)),
	} {
		if secret, _, err := ours.Secret(peer); !errors.Is(err, ErrPeerKey) {
			t.Errorf("%s: got secret %q, err %v", name, secret, err)
		}
	}
	if _, _, err := ours.Secret(exchangeText(big.NewInt(2).Bytes())); err != nil {
		t.Errorf("a short public key that other clients send without padding should work: %v", err)
	}
}

func TestHandshakesAreReadTheWayEachClientWritesThem(t *testing.T) {
	for text, want := range map[string]Handshake{
		"DH1080_INIT abc":       {Public: "abc"},
		"DH1080_INIT abc CBC":   {Public: "abc", CBC: true},
		"DH1080_INIT_cbc abc":   {Public: "abc", CBC: true, Joined: true},
		"DH1080_INIT_CBC abc":   {Public: "abc", CBC: true, Joined: true},
		"DH1080_FINISH abc":     {Public: "abc", Answer: true},
		"DH1080_FINISH abc CBC": {Public: "abc", CBC: true, Answer: true},
		"DH1080_FINISH_cbc abc": {Public: "abc", CBC: true, Answer: true, Joined: true},
	} {
		if got, ok := ParseHandshake(text); !ok || got != want {
			t.Errorf("%q = %+v, %v", text, got, ok)
		}
	}
	for _, text := range []string{"", "DH1080_INIT", "DH1080_INITabc def", "hello there", "DH1080_FINISH a b c", "dh1080_init abc"} {
		if got, ok := ParseHandshake(text); ok {
			t.Errorf("%q should not be a handshake, got %+v", text, got)
		}
	}
	if got := (Handshake{Public: "abc", CBC: true}).String(); got != "DH1080_INIT abc CBC" {
		t.Errorf("offer = %q", got)
	}
	if got := (Handshake{Public: "abc", Answer: true}).String(); got != "DH1080_FINISH abc" {
		t.Errorf("answer = %q", got)
	}
	asked, _ := ParseHandshake("DH1080_INIT_cbc abc")
	if got := (Handshake{Public: "def", CBC: asked.CBC, Answer: true, Joined: asked.Joined}).String(); got != "DH1080_FINISH_cbc def" {
		t.Errorf("answer to an offer in the Mircryption form = %q, want the same form back", got)
	}
}

func TestAnOwnKeyNeverEndsInBitsThatOtherClientsCutOff(t *testing.T) {
	start, cut := big.NewInt(1<<40), 0
	for step := range int64(600) {
		private := new(big.Int).Add(start, big.NewInt(step))
		public := new(big.Int).Exp(exchangeBase, private, exchangePrime).Bytes()
		if len(public) != exchangeSize {
			continue
		}
		exchange := exchangeFrom(private)
		if public[exchangeSize-1]&63 != 0 {
			if exchange == nil || strings.HasSuffix(exchange.Public(), "AA") {
				t.Fatalf("step %d: an ordinary key was turned down or ends in an empty group", step)
			}
			continue
		}
		cut++
		if exchange != nil {
			t.Fatalf("step %d: %q ends in zero bits, which weechat and The Lounge drop while decoding", step, exchange.Public())
		}
	}
	if cut == 0 {
		t.Fatal("no key in the sample ends in zero bits, so nothing was checked")
	}
}
