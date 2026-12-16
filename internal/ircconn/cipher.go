package ircconn

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/fish"
)

var (
	ErrKeyChanged = errors.New("ircconn: the Blowfish key of this conversation changed, send again")
	ErrNoExchange = errors.New("ircconn: a key exchange needs one nickname")
)

type held struct {
	key    domain.CipherKey
	cipher *fish.Cipher
}

type exchange struct {
	nick  string
	offer *fish.Exchange
	asked time.Time
	again bool
	timer *time.Timer
}

type ciphers struct {
	keys    map[string]held
	topics  map[string]bool
	asking  map[string]*exchange
	answers *rate.Limiter
}

const statusMarks = "~&@%+"

var spokenVerbs = []string{"PRIVMSG", "NOTICE", "CPRIVMSG", "CNOTICE", "WALLCHOPS", "WALLVOICES"}

func newCiphers(keys map[string]domain.CipherKey) ciphers {
	kept := ciphers{keys: make(map[string]held, len(keys)), topics: make(map[string]bool), asking: make(map[string]*exchange), answers: rate.NewLimiter(rate.Every(2*time.Second), 3)}
	for target, key := range keys {
		if cipher, err := cipherOf(key); err == nil {
			kept.keys[domain.Fold(target)] = held{key: key, cipher: cipher}
		}
	}
	return kept
}

func cipherOf(key domain.CipherKey) (*fish.Cipher, error) {
	return fish.New(key.Secret, key.Mode == domain.CipherCBC)
}

func (s *Session) SetKey(target string, key domain.CipherKey) error {
	cipher, err := cipherOf(key)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.ciphers.keys[domain.Fold(target)] = held{key: key, cipher: cipher}
	s.mu.Unlock()
	return nil
}

func (s *Session) OpenTopic(channel string) (domain.Topic, bool) {
	folded := domain.Fold(channel)
	s.mu.Lock()
	defer s.mu.Unlock()
	topic, known := s.topics.known[folded]
	cipher := s.ciphers.keys[folded].cipher
	if !known || cipher == nil || !fish.Sealed(topic.Text) {
		return domain.Topic{}, false
	}
	opened, err := cipher.Open(topic.Text)
	if err != nil {
		return domain.Topic{}, false
	}
	topic.Text, topic.Style = Styled(opened)
	s.topics.known[folded] = topic
	return topic, true
}

func (s *Session) topicText(channel, text string) string {
	folded := domain.Fold(channel)
	s.mu.Lock()
	if fish.Sealed(text) {
		s.ciphers.topics[folded] = true
	} else {
		delete(s.ciphers.topics, folded)
	}
	s.mu.Unlock()
	return s.unsealed(channel, text)
}

func (s *Session) TopicSealed(channel string) bool {
	folded := domain.Fold(channel)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ciphers.topics[folded] && s.ciphers.keys[folded].cipher != nil
}

func (s *Session) SetKeys(keys map[string]domain.CipherKey) {
	kept := newCiphers(keys).keys
	s.mu.Lock()
	s.ciphers.keys = kept
	s.mu.Unlock()
}

func (s *Session) ClearKey(target string) {
	s.mu.Lock()
	delete(s.ciphers.keys, domain.Fold(target))
	s.mu.Unlock()
}

func statusPrefixes(support map[string]string) string {
	_, ranks, _ := strings.Cut(support["PREFIX"], ")")
	return support["STATUSMSG"] + strings.Map(func(mark rune) rune {
		if strings.ContainsRune(support["CHANTYPES"], mark) {
			return -1
		}
		return mark
	}, ranks+statusMarks)
}

func (s *Session) unprefixed(target string) string {
	marks := statusPrefixes(s.conn.ISupport())
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(target) > 1 && s.ciphers.keys[domain.Fold(target)].cipher == nil && strings.IndexByte(marks, target[0]) >= 0 && domain.IsChannelName(target[1:]) {
		target = target[1:]
	}
	return target
}

func (s *Session) TopicLen() int {
	limit, _ := strconv.Atoi(s.conn.ISupport()["TOPICLEN"])
	return limit
}

func (s *Session) cipherFor(target string) *fish.Cipher {
	folded := domain.Fold(s.unprefixed(target))
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ciphers.keys[folded].cipher
}

func (s *Session) sendCipher(target string, given *domain.CipherKey) (*fish.Cipher, error) {
	if given != nil {
		return cipherOf(*given)
	}
	switch {
	case s.cipherFor(target) == nil:
		return nil, nil
	case s.unprefixed(target) != target:
		return nil, RefusedError{Target: target, Reason: "A Blowfish key is set for " + s.unprefixed(target) + ". A message to only part of the channel cannot be encrypted from here."}
	}
	return nil, ErrKeyChanged
}

func (s *Session) keyedBy(message ircmsg.Message, line Line) string {
	if room := s.unprefixed(message.Params[0]); domain.IsChannelName(room) {
		return room
	}
	if line.Self {
		return message.Params[0]
	}
	return line.Nick
}

func (s *Session) sealedFor(target, text string) (string, error) {
	for each := range strings.SplitSeq(target, ",") {
		cipher := s.cipherFor(each)
		if cipher == nil {
			continue
		}
		if each != target {
			return "", keyedRefusal(each)
		}
		if cipher.Fits(s.conn.MaxMessageLength(target)) < len(text) {
			return "", ErrTooLong
		}
		if !fish.Sealable(text) {
			return "", unsealable(target)
		}
		return cipher.Seal(text)
	}
	return text, nil
}

func (s *Session) unsealed(target, text string) string {
	if !fish.Sealed(text) {
		return text
	}
	if cipher := s.cipherFor(target); cipher != nil {
		if opened, err := cipher.Open(text); err == nil {
			return opened
		}
	}
	return text
}

func (line *Line) open(cipher *fish.Cipher, text string) string {
	switch {
	case fish.Sealed(text):
		if cipher != nil {
			if opened, err := cipher.Open(text); err == nil {
				return opened
			}
		}
		line.Secrecy = domain.SecrecySealed
	case cipher != nil:
		line.Secrecy = domain.SecrecyPlain
	}
	return text
}

func unsealable(target string) RefusedError {
	return RefusedError{Target: target, Reason: "Text with control characters cannot be encrypted."}
}

func keyedRefusal(target string) RefusedError {
	return RefusedError{Target: target, Reason: "A Blowfish key is set here, so a raw command would go out unencrypted. Use /msg, /me or /notice."}
}

func exchangeLine(nick, text string) Line {
	return Line{Target: nick, Kind: domain.KindError, Text: text, Time: time.Now()}
}

func (s *Session) hush(nick, text string) error {
	var entry *awaited
	if s.negotiated(echoCap) {
		entry = s.expect(&awaited{command: "NOTICE", target: nick, payload: text, hidden: true})
	}
	err := s.conn.Send("NOTICE", nick, text)
	if err != nil && entry != nil {
		s.unexpect(entry)
	}
	return err
}

func (s *Session) ExchangeKey(ctx context.Context, nick string) error {
	if !s.online() {
		return ErrOffline
	}
	if nick == "" || strings.ContainsAny(nick, " ,") || domain.IsChannelName(nick) || s.isSelf(nick) {
		return ErrNoExchange
	}
	if err := s.limiter.Wait(ctx); err != nil {
		return fmt.Errorf("wait for send slot: %w", err)
	}
	if err := s.offer(nick, false); err != nil {
		return fmt.Errorf("%w: %w", ErrOffline, err)
	}
	s.sink.Line(exchangeLine(nick, "Asked "+nick+" for a Blowfish key exchange."))
	return nil
}

func (s *Session) offer(nick string, again bool) error {
	offer, err := fish.NewExchange()
	if err != nil {
		return err
	}
	folded := domain.Fold(nick)
	asking := &exchange{nick: nick, offer: offer, asked: time.Now(), again: again}
	asking.timer = time.AfterFunc(s.timing.ExchangeWait, func() { s.expire(folded, asking) })
	s.mu.Lock()
	if earlier := s.ciphers.asking[folded]; earlier != nil {
		earlier.timer.Stop()
	}
	s.ciphers.asking[folded] = asking
	s.mu.Unlock()
	if err := s.hush(nick, fish.Handshake{Public: offer.Public(), CBC: true}.String()); err != nil {
		s.forgetExchange(folded, asking)
		return err
	}
	return nil
}

func (s *Session) forgetExchange(folded string, asking *exchange) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ciphers.asking[folded] != asking {
		return false
	}
	asking.timer.Stop()
	delete(s.ciphers.asking, folded)
	return true
}

func (s *Session) expire(folded string, asking *exchange) {
	if s.forgetExchange(folded, asking) {
		s.sink.Line(exchangeLine(asking.nick, asking.nick+" did not answer the key exchange. Their client may not know Blowfish."))
	}
}

func (s *Session) dropExchangesLocked() {
	for folded, asking := range s.ciphers.asking {
		asking.timer.Stop()
		delete(s.ciphers.asking, folded)
	}
}

func (s *Session) onHandshake(nick, text string) bool {
	shake, ok := fish.ParseHandshake(text)
	if !ok {
		return false
	}
	folded := domain.Fold(nick)
	s.mu.Lock()
	asking := s.ciphers.asking[folded]
	standing := fish.NoKey
	if kept, keyed := s.ciphers.keys[folded]; keyed {
		standing = fish.ChosenKey
		if kept.key.Exchanged {
			standing = fish.ExchangedKey
		}
	}
	s.mu.Unlock()
	switch shake.Move(standing, asking != nil) {
	case fish.Ignore:
		return false
	case fish.Decline:
		s.sink.Line(exchangeLine(nick, nick+" asked for a Blowfish key exchange. The key you saved stays. /keyx "+nick+" replaces it."))
	case fish.Reply:
		s.answerExchange(nick, shake)
	case fish.Finish:
		s.finishExchange(folded, asking, shake)
	}
	return true
}

func (s *Session) answerExchange(nick string, shake fish.Handshake) {
	if !s.ciphers.answers.Allow() {
		return
	}
	answer, secret, err := fish.Answer(shake.Public)
	if err != nil {
		s.sink.Line(exchangeLine(nick, nick+" sent a key that cannot be used. No Blowfish key was exchanged."))
		return
	}
	if s.hush(nick, fish.Handshake{Public: answer.Public(), CBC: shake.CBC, Answer: true, Joined: shake.Joined}.String()) != nil {
		return
	}
	s.exchanged(nick, secret, shake.CBC)
}

func (s *Session) finishExchange(folded string, asking *exchange, shake fish.Handshake) {
	secret, agreed, err := asking.offer.Secret(shake.Public)
	if err == nil && !agreed && !asking.again && s.offer(asking.nick, true) == nil {
		return
	}
	if !s.forgetExchange(folded, asking) {
		return
	}
	if err != nil {
		s.sink.Line(exchangeLine(asking.nick, asking.nick+" sent a key that cannot be used. No Blowfish key was exchanged."))
		return
	}
	s.exchanged(asking.nick, secret, shake.CBC)
}

func (s *Session) exchanged(nick, secret string, cbc bool) {
	key := domain.CipherKey{Secret: secret, Mode: domain.CipherECB, Exchanged: true}
	if cbc {
		key.Mode = domain.CipherCBC
	}
	if s.SetKey(nick, key) != nil {
		return
	}
	line := exchangeLine(nick, "Exchanged a Blowfish key with "+nick+" ("+strings.ToUpper(string(key.Mode))+"). What you send here is encrypted now. The exchange cannot prove who is on the other side.")
	line.Key = &key
	s.sink.Line(line)
}
