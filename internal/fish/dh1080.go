package fish

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"math/big"
	"strings"
)

const (
	exchangeSize = 135
	answerDraws  = 16

	offerVerb     = "DH1080_INIT"
	answerVerb    = "DH1080_FINISH"
	chainedVerb   = "_cbc"
	chainedSuffix = "CBC"
)

var (
	ErrPeerKey = errors.New("the other side sent a key that cannot be used")

	exchangePrime, _ = new(big.Int).SetString(
		"FBE1022E23D213E8ACFA9AE8B9DFADA3EA6B7AC7A7B7E95AB5EB2DF858921FEADE95E6AC7BE7DE6ADBAB8A783E7AF7A7FA6A2B7BEB1E72EAE2B72F9FA2BFB2A2"+
			"EFBEFAC868BADB3E828FA8BADFADA3E4CC1BE7E8AFE85E9698A783EB68FA07A77AB6AD7BEB618ACF9CA2897EB28A6189EFA07AB99A8A7FA9AE299EFA7BA66D"+
			"EAFEFBEFBF0B7D8B", 16)
	exchangeBase = big.NewInt(2)
	exchangeTop  = new(big.Int).Sub(exchangePrime, big.NewInt(1))
)

type Exchange struct {
	private *big.Int
	public  *big.Int
}

func NewExchange() (*Exchange, error) {
	for {
		private, err := rand.Int(rand.Reader, exchangePrime)
		if err != nil {
			return nil, err
		}
		if exchange := exchangeFrom(private); exchange != nil {
			return exchange, nil
		}
	}
}

func exchangeFrom(private *big.Int) *Exchange {
	if private.Cmp(exchangeBase) < 0 {
		return nil
	}
	public := new(big.Int).Exp(exchangeBase, private, exchangePrime)
	if raw := public.Bytes(); len(raw) != exchangeSize || raw[exchangeSize-1]&63 == 0 {
		return nil
	}
	return &Exchange{private: private, public: public}
}

func (e *Exchange) Public() string {
	return exchangeText(e.public.FillBytes(make([]byte, exchangeSize)))
}

func (e *Exchange) Secret(peer string) (secret string, agreed bool, err error) {
	raw, err := exchangeBytes(peer)
	if err != nil || len(raw) == 0 || len(raw) > exchangeSize {
		return "", false, ErrPeerKey
	}
	theirs := new(big.Int).SetBytes(raw)
	if theirs.Cmp(big.NewInt(1)) <= 0 || theirs.Cmp(exchangeTop) >= 0 {
		return "", false, ErrPeerKey
	}
	shared := new(big.Int).Exp(theirs, e.private, exchangePrime)
	digest := sha256.Sum256(shared.FillBytes(make([]byte, exchangeSize)))
	return exchangeText(digest[:]), len(shared.Bytes()) == exchangeSize, nil
}

func Answer(peer string) (*Exchange, string, error) {
	for range answerDraws {
		exchange, err := NewExchange()
		if err != nil {
			return nil, "", err
		}
		secret, agreed, err := exchange.Secret(peer)
		if err != nil {
			return nil, "", err
		}
		if agreed {
			return exchange, secret, nil
		}
	}
	return nil, "", ErrPeerKey
}

func exchangeText(raw []byte) string {
	text := base64.StdEncoding.EncodeToString(raw)
	if trimmed := strings.TrimRight(text, "="); trimmed != text {
		return trimmed
	}
	return text + "A"
}

func exchangeBytes(text string) ([]byte, error) {
	if len(text)%4 == 1 && strings.HasSuffix(text, "A") {
		text = text[:len(text)-1]
	}
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(text, "="))
}

type Handshake struct {
	Public string
	CBC    bool
	Answer bool
	Joined bool
}

func ParseHandshake(text string) (Handshake, bool) {
	fields := strings.Fields(text)
	if len(fields) < 2 || len(fields) > 3 {
		return Handshake{}, false
	}
	shake := Handshake{Public: fields[1], CBC: len(fields) == 3 && strings.EqualFold(fields[2], chainedSuffix)}
	switch {
	case fields[0] == offerVerb:
	case strings.EqualFold(fields[0], offerVerb+chainedVerb):
		shake.CBC, shake.Joined = true, true
	case fields[0] == answerVerb:
		shake.Answer = true
	case strings.EqualFold(fields[0], answerVerb+chainedVerb):
		shake.CBC, shake.Joined, shake.Answer = true, true, true
	default:
		return Handshake{}, false
	}
	return shake, true
}

type Standing int

const (
	NoKey Standing = iota
	ExchangedKey
	ChosenKey
)

type Move int

const (
	Ignore Move = iota
	Reply
	Decline
	Finish
	Hold
	Yield
)

func (h Handshake) Move(held Standing, offered string) Move {
	switch {
	case h.Answer && offered != "":
		return Finish
	case h.Answer:
		return Ignore
	case offered != "" && offered <= h.Public:
		return Hold
	case offered != "":
		return Yield
	case held == ChosenKey:
		return Decline
	default:
		return Reply
	}
}

func (h Handshake) String() string {
	verb := offerVerb
	if h.Answer {
		verb = answerVerb
	}
	switch {
	case h.Joined:
		return verb + chainedVerb + " " + h.Public
	case h.CBC:
		return verb + " " + h.Public + " " + chainedSuffix
	}
	return verb + " " + h.Public
}
