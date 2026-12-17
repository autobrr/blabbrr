package ircconn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/fish"
	"github.com/s0up4200/blabbrr/internal/moderation"
)

var (
	ErrKeyChanged = errors.New("ircconn: the Blowfish key of this conversation changed, send again")
	ErrNoExchange = errors.New("ircconn: a key exchange needs one nickname")

	ErrTopicUnknown = errors.New("ircconn: the topic of this channel has not been read yet")
	ErrTopicChanged = errors.New("ircconn: the Blowfish key or the encrypted topic of this channel changed")

	errAsking = errors.New("ircconn: a key exchange with this nickname is waiting for an answer")
)

type held struct {
	key    domain.CipherKey
	cipher *fish.Cipher
}

func (h held) keyed() bool { return h.cipher != nil || h.key.Unreadable }

type exchange struct {
	nick  string
	offer *fish.Exchange
	since time.Time
	again bool
	timer *time.Timer
	yield *time.Timer
	held  *answered
	given bool
}

type answered struct {
	finish string
	secret string
	cbc    bool
}

type ciphers struct {
	keys    map[string]held
	topics  map[string]string
	sent    map[string][]outgoing
	queued  uint64
	asking  map[string]*exchange
	answers *rate.Limiter
}

type outgoing struct {
	id     uint64
	text   string
	sealed bool
}

const (
	statusMarks = "~&@%+"
	sentMemory  = 16
)

var spokenVerbs = []string{"PRIVMSG", "NOTICE", "CPRIVMSG", "CNOTICE", "WALLCHOPS", "WALLVOICES"}

func newCiphers(keys map[string]domain.CipherKey) ciphers {
	kept := ciphers{keys: make(map[string]held, len(keys)), topics: make(map[string]string), sent: make(map[string][]outgoing), asking: make(map[string]*exchange), answers: rate.NewLimiter(rate.Every(2*time.Second), 3)}
	for target, key := range keys {
		cipher, err := cipherOf(key)
		if key.Unreadable || err != nil {
			key.Unreadable, cipher = true, nil
		}
		kept.keys[domain.Fold(target)] = held{key: key, cipher: cipher}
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
	folded := domain.Fold(target)
	s.mu.Lock()
	s.forgetLocked(folded, s.ciphers.asking[folded])
	s.ciphers.keys[folded] = held{key: key, cipher: cipher}
	s.mu.Unlock()
	return nil
}

func (s *Session) Holds(target string, key domain.CipherKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ciphers.keys[domain.Fold(target)].key == key
}

func (s *Session) OpenTopic(channel string) (domain.Topic, bool) {
	folded := domain.Fold(channel)
	s.mu.Lock()
	defer s.mu.Unlock()
	topic, known := s.topics.known[folded]
	raw, sealed := s.ciphers.topics[folded]
	cipher := s.ciphers.keys[folded].cipher
	if !known || !sealed || cipher == nil {
		return domain.Topic{}, false
	}
	opened, err := cipher.Open(raw)
	if err != nil {
		return domain.Topic{}, false
	}
	topic.Text, topic.Style = Styled(opened)
	topic.Sealed = true
	s.topics.known[folded] = topic
	return topic, true
}

func (s *Session) topicText(channel, text string) (string, bool) {
	s.mu.Lock()
	s.recordTopicLocked(domain.Fold(channel), text, false)
	s.mu.Unlock()
	return s.opened(channel, text)
}

func (s *Session) opened(channel, text string) (string, bool) {
	opened := s.unsealed(channel, text)
	return opened, opened != text
}

func (s *Session) topicChanged(channel, text string, self bool) (string, bool) {
	folded := domain.Fold(channel)
	s.mu.Lock()
	s.recordTopicLocked(folded, text, s.echoedLocked(folded, text, self))
	s.mu.Unlock()
	return s.opened(channel, text)
}

func (s *Session) echoedLocked(folded, text string, self bool) bool {
	if !self {
		delete(s.ciphers.sent, folded)
		return false
	}
	queue := s.ciphers.sent[folded]
	index := slices.IndexFunc(queue, func(out outgoing) bool { return out.text == text || text != "" && strings.HasPrefix(out.text, text) })
	if index < 0 {
		return false
	}
	sealed := queue[index].sealed
	if index == len(queue)-1 {
		delete(s.ciphers.sent, folded)
	} else {
		s.ciphers.sent[folded] = queue[index+1:]
	}
	return sealed
}

func (s *Session) topicSent(channel string, sealed bool) func(moderation.Step) func() {
	folded := domain.Fold(channel)
	return func(step moderation.Step) func() {
		if step.Command != "TOPIC" || len(step.Params) < 2 {
			return nil
		}
		return s.queueTopicLocked(folded, step.Params[len(step.Params)-1], sealed)
	}
}

func (s *Session) queueTopicLocked(folded, text string, sealed bool) func() {
	if !s.ciphers.keys[folded].keyed() {
		return nil
	}
	queue := s.ciphers.sent[folded]
	if len(queue) >= sentMemory {
		drop := max(slices.IndexFunc(queue, func(out outgoing) bool { return !out.sealed }), 0)
		queue = slices.Delete(queue, drop, drop+1)
	}
	s.ciphers.queued++
	id := s.ciphers.queued
	s.ciphers.sent[folded] = append(queue, outgoing{id: id, text: text, sealed: sealed})
	return func() {
		if queue := slices.DeleteFunc(s.ciphers.sent[folded], func(out outgoing) bool { return out.id == id }); len(queue) > 0 {
			s.ciphers.sent[folded] = queue
		} else {
			delete(s.ciphers.sent, folded)
		}
	}
}

func (s *Session) sealedOnItsWayLocked(folded string) bool {
	return slices.ContainsFunc(s.ciphers.sent[folded], func(out outgoing) bool { return out.sealed })
}

func (s *Session) recordTopicLocked(folded, text string, sealed bool) {
	if sealed || fish.Sealed(text) {
		s.ciphers.topics[folded] = text
	} else {
		delete(s.ciphers.topics, folded)
	}
}

type TopicState struct {
	Key      domain.CipherKey
	Known    bool
	Sealed   bool
	Encrypts bool
}

func (s *Session) TopicSealed(channel string) (TopicState, error) {
	folded, joined := domain.Fold(channel), s.roster.Seat(channel, "", "").Joined
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.ciphers.keys[folded]
	seen := TopicState{Key: kept.key}
	switch {
	case !s.registered:
		return seen, ErrOffline
	case !kept.keyed() || !joined:
		return seen, nil
	case !s.topicKnownLocked(folded):
		return seen, ErrTopicUnknown
	}
	_, sealed := s.ciphers.topics[folded]
	seen.Known, seen.Sealed = true, sealed || s.sealedOnItsWayLocked(folded)
	return seen, nil
}

func (s *Session) topicKnownLocked(folded string) bool {
	_, known := s.topics.known[folded]
	return known && !s.topics.awaiting[folded] && !s.topics.stale[folded]
}

func (s *Session) topicAllowed(channel string, seen TopicState) func() bool {
	folded := domain.Fold(channel)
	return func() bool {
		kept := s.ciphers.keys[folded]
		switch {
		case kept.key != seen.Key:
			return false
		case seen.Encrypts || !kept.keyed():
			return true
		}
		_, sealed := s.ciphers.topics[folded]
		return !sealed && !s.sealedOnItsWayLocked(folded) && s.topicKnownLocked(folded)
	}
}

func (s *Session) Reopened(channel, shown string) (domain.Topic, bool) {
	folded := domain.Fold(channel)
	s.mu.Lock()
	raw, sealed := s.ciphers.topics[folded]
	cipher := s.ciphers.keys[folded].cipher
	s.mu.Unlock()
	if !sealed || cipher == nil {
		return domain.Topic{}, false
	}
	if text, _ := Styled(raw); text != shown {
		return domain.Topic{}, false
	}
	opened, err := cipher.Open(raw)
	if err != nil {
		return domain.Topic{}, false
	}
	topic := domain.Topic{Sealed: true}
	topic.Text, topic.Style = Styled(opened)
	return topic, true
}

func (s *Session) unreadableKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var targets []string
	for target, kept := range s.ciphers.keys {
		if kept.key.Unreadable {
			targets = append(targets, target)
		}
	}
	slices.Sort(targets)
	return targets
}

func (s *Session) AdoptKeys(keys map[string]domain.CipherKey) {
	adopted := newCiphers(keys).keys
	began := make(map[string]domain.CipherKey, len(s.config.Keys))
	for target, key := range s.config.Keys {
		began[domain.Fold(target)] = key
	}
	s.mu.Lock()
	for folded, now := range s.ciphers.keys {
		if chosen, keyed := adopted[folded]; now.key.Exchanged && now.key != began[folded] && (!keyed || chosen.key.Exchanged) {
			adopted[folded] = now
		}
	}
	s.ciphers.keys = adopted
	s.mu.Unlock()
}

func (s *Session) ClearKey(target string) (waiting bool) {
	folded := domain.Fold(target)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.ciphers.keys, folded)
	return s.forgetLocked(folded, s.ciphers.asking[folded])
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
	return s.unprefixedLocked(target, marks)
}

func (s *Session) unprefixedLocked(target, marks string) string {
	for len(target) > 1 && !s.ciphers.keys[domain.Fold(target)].keyed() && strings.IndexByte(marks, target[0]) >= 0 {
		rest := target[1:]
		bare := strings.TrimLeft(rest, marks)
		if !domain.IsChannelName(rest) && !domain.IsChannelName(bare) && !s.ciphers.keys[domain.Fold(bare)].keyed() {
			break
		}
		target = rest
	}
	return target
}

func (s *Session) keyedAnyLocked(target, marks string) bool {
	for _, each := range andPieces(target) {
		if s.ciphers.keys[domain.Fold(s.unprefixedLocked(each, marks))].keyed() {
			return true
		}
	}
	return false
}

func andPieces(target string) []string {
	pieces := strings.Split(target, ",")
	if len(pieces) == 1 {
		return pieces
	}
	return append([]string{target}, pieces...)
}

func (s *Session) TopicRoom(channel string) int {
	room := s.conn.MaxMessageLength(channel)
	if limit, _ := strconv.Atoi(s.conn.ISupport()["TOPICLEN"]); limit > 0 {
		room = min(room, limit)
	}
	return room
}

func (s *Session) heldFor(target string) held {
	folded := domain.Fold(s.unprefixed(target))
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ciphers.keys[folded]
}

func (s *Session) cipherFor(target string) *fish.Cipher {
	return s.heldFor(target).cipher
}

func (s *Session) sendCipher(target string, given *domain.CipherKey) (*fish.Cipher, domain.CipherKey, error) {
	if strings.Contains(target, ",") {
		if given != nil {
			return nil, domain.CipherKey{}, severalRefusal(target, target)
		}
		for _, each := range andPieces(target) {
			bare := s.unprefixed(each)
			switch kept := s.heldFor(each); {
			case kept.key.Unreadable:
				return nil, domain.CipherKey{}, unreadable(bare)
			case kept.keyed():
				return nil, domain.CipherKey{}, severalRefusal(target, bare)
			}
		}
		return nil, domain.CipherKey{}, nil
	}
	kept, bare := s.heldFor(target), s.unprefixed(target)
	switch {
	case kept.key.Unreadable || given != nil && given.Unreadable:
		return nil, kept.key, unreadable(bare)
	case given != nil && (kept.key == *given || !kept.keyed()):
		cipher, err := cipherOf(*given)
		return cipher, kept.key, err
	case given == nil && kept.cipher == nil:
		return nil, kept.key, nil
	case given == nil && bare != target && domain.IsChannelName(bare):
		return nil, kept.key, RefusedError{Target: target, Reason: "A Blowfish key is set for " + bare + ". A message to only part of the channel cannot be encrypted from here."}
	case given == nil && bare != target:
		return nil, kept.key, RefusedError{Target: target, Reason: "A Blowfish key is set for " + bare + ". A message to " + target + " cannot be encrypted from here."}
	}
	return nil, kept.key, ErrKeyChanged
}

func severalRefusal(target, keyed string) RefusedError {
	return RefusedError{Target: target, Reason: "A Blowfish key is set for " + keyed + ". A message to several targets at once cannot be encrypted from here."}
}

func (s *Session) holders(message ircmsg.Message, line Line) (string, held, held) {
	marks := statusPrefixes(s.conn.ISupport())
	s.mu.Lock()
	defer s.mu.Unlock()
	room := line.Nick
	switch bare := s.unprefixedLocked(message.Params[0], marks); {
	case domain.IsChannelName(bare):
		room = bare
	case line.Self:
		room = message.Params[0]
	}
	kept := s.ciphers.keys[domain.Fold(s.unprefixedLocked(room, marks))]
	if domain.Fold(line.Target) == domain.Fold(room) {
		return room, kept, kept
	}
	return room, kept, s.ciphers.keys[domain.Fold(line.Target)]
}

func opener(room string, kept, there held) held {
	if domain.IsChannelName(room) && !kept.keyed() {
		return there
	}
	return kept
}

func (s *Session) sealedFor(target, text string) (string, []domain.CipherKey, error) {
	var keys []domain.CipherKey
	for _, each := range andPieces(target) {
		kept := s.heldFor(each)
		keys = append(keys, kept.key)
		if kept.key.Unreadable {
			return "", nil, unreadable(s.unprefixed(each))
		}
		cipher := kept.cipher
		if cipher == nil {
			continue
		}
		switch {
		case strings.Contains(target, ","):
			return "", nil, severalRefusal(target, s.unprefixed(each))
		case each != target:
			return "", nil, keyedRefusal(each)
		}
		if cipher.Fits(s.conn.MaxMessageLength(target)) < len(text) {
			return "", nil, ErrTooLong
		}
		if !fish.Sealable(text) {
			return "", nil, unsealable(target)
		}
		sealed, err := cipher.Seal(text)
		return sealed, keys, err
	}
	return text, keys, nil
}

func (s *Session) sameKeysLocked(target, marks string, keys []domain.CipherKey) bool {
	index := 0
	for _, each := range andPieces(target) {
		if index >= len(keys) || s.ciphers.keys[domain.Fold(s.unprefixedLocked(each, marks))].key != keys[index] {
			return false
		}
		index++
	}
	return index == len(keys)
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

func (line *Line) open(kept held, text string) string {
	switch {
	case fish.Sealed(text):
		if kept.cipher != nil {
			if opened, err := kept.cipher.Open(text); err == nil {
				return opened
			}
		}
		line.Secrecy = domain.SecrecySealed
	case kept.keyed():
		line.Secrecy = domain.SecrecyPlain
	}
	return text
}

func rawRefusal(target string, kept held, topic bool) RefusedError {
	switch {
	case kept.key.Unreadable:
		return unreadable(target)
	case topic:
		return RefusedError{Target: target, Reason: "A Blowfish key is set here, so a raw TOPIC would go out unencrypted. Use /topic or /topic+."}
	}
	return keyedRefusal(target)
}

func (s *Session) missedHandshake(nick, text string) bool {
	shake, ok := fish.ParseHandshake(text)
	if !ok {
		return false
	}
	if !shake.Answer {
		s.sink.Line(exchangeLine(nick, nick+" asked for a Blowfish key exchange while blabbrr was away. /keyx "+nick+" starts one."))
	}
	return true
}

func unsealable(target string) RefusedError {
	return RefusedError{Target: target, Reason: "Text with control characters cannot be encrypted."}
}

func unreadable(target string) RefusedError {
	return RefusedError{Target: target, Reason: "blabbrr cannot read the Blowfish key saved for " + target + " with the current encryption key. Save the key again, or remove it with /delkey " + target + "."}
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
	switch err := s.offer(nick); {
	case errors.Is(err, errAsking):
		return RefusedError{Target: nick, Reason: "A key exchange with " + nick + " is still waiting for an answer. It ends on its own if none comes, or now with /delkey " + nick + ", which also removes a saved key."}
	case err != nil:
		return fmt.Errorf("%w: %w", ErrOffline, err)
	}
	s.sink.Line(exchangeLine(nick, "Asked "+nick+" for a Blowfish key exchange."))
	return nil
}

func (s *Session) offer(nick string) error {
	offer, err := fish.NewExchange()
	if err != nil {
		return err
	}
	s.mu.Lock()
	asking, err := s.askLocked(nick, offer, false)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.ask(asking)
}

func (s *Session) askLocked(nick string, offer *fish.Exchange, again bool) (*exchange, error) {
	folded := domain.Fold(nick)
	if s.ciphers.asking[folded] != nil {
		return nil, errAsking
	}
	asking := &exchange{nick: nick, offer: offer, since: time.Now(), again: again}
	asking.timer = time.AfterFunc(s.timing.ExchangeWait, func() { s.expire(folded, asking) })
	s.ciphers.asking[folded] = asking
	return asking, nil
}

func (s *Session) ask(asking *exchange) error {
	if err := s.hush(asking.nick, fish.Handshake{Public: asking.offer.Public(), CBC: true}.String()); err != nil {
		s.forgetExchange(domain.Fold(asking.nick), asking)
		return err
	}
	return nil
}

func (s *Session) forgetLocked(folded string, asking *exchange) bool {
	if asking == nil || s.ciphers.asking[folded] != asking {
		return false
	}
	asking.timer.Stop()
	if asking.yield != nil {
		asking.yield.Stop()
	}
	delete(s.ciphers.asking, folded)
	return true
}

func (s *Session) forgetExchange(folded string, asking *exchange) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.forgetLocked(folded, asking)
}

func (s *Session) expire(folded string, asking *exchange) {
	s.mu.Lock()
	if s.ciphers.asking[folded] != asking || asking.given {
		s.mu.Unlock()
		return
	}
	reply := asking.held
	if reply == nil {
		s.forgetLocked(folded, asking)
		s.mu.Unlock()
		s.sink.Line(exchangeLine(asking.nick, asking.nick+" did not answer the key exchange. Their client may not know Blowfish."))
		return
	}
	asking.given = true
	s.mu.Unlock()
	if s.hush(asking.nick, reply.finish) != nil {
		s.forgetExchange(folded, asking)
		return
	}
	s.exchanged(asking.nick, reply.secret, reply.cbc, func() bool { return s.forgetLocked(folded, asking) })
}

func (s *Session) dropExchangesLocked() {
	for folded, asking := range s.ciphers.asking {
		s.forgetLocked(folded, asking)
	}
}

func (s *Session) onHandshake(nick, text string) bool {
	shake, ok := fish.ParseHandshake(text)
	if !ok {
		return false
	}
	folded := domain.Fold(nick)
	s.mu.Lock()
	asking, offered := s.ciphers.asking[folded], ""
	if asking != nil {
		offered = asking.offer.Public()
	}
	standing := fish.NoKey
	if kept, keyed := s.ciphers.keys[folded]; keyed {
		standing = fish.ChosenKey
		if kept.key.Exchanged {
			standing = fish.ExchangedKey
		}
	}
	s.mu.Unlock()
	switch shake.Move(standing, offered) {
	case fish.Ignore:
		return false
	case fish.Hold:
		s.holdOffer(folded, asking, shake, 3*s.timing.CrossedWait)
	case fish.Yield:
		s.holdOffer(folded, asking, shake, s.timing.CrossedWait)
	case fish.Decline:
		s.sink.Line(exchangeLine(nick, nick+" asked for a Blowfish key exchange. The key you saved stays. /keyx "+nick+" replaces it."))
	case fish.Reply:
		if s.ciphers.answers.Allow() {
			s.answerExchange(nick, shake)
		}
	case fish.Finish:
		s.finishExchange(folded, asking, shake)
	}
	return true
}

func answerTo(shake fish.Handshake) (answered, error) {
	answer, secret, err := fish.Answer(shake.Public)
	if err != nil {
		return answered{}, err
	}
	finish := fish.Handshake{Public: answer.Public(), CBC: shake.CBC, Answer: true, Joined: shake.Joined}
	return answered{finish: finish.String(), secret: secret, cbc: shake.CBC}, nil
}

func (s *Session) holdOffer(folded string, asking *exchange, shake fish.Handshake, patience time.Duration) {
	reply, err := answerTo(shake)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ciphers.asking[folded] != asking {
		return
	}
	asking.held = &reply
	if asking.yield == nil {
		asking.yield = time.AfterFunc(time.Until(asking.since.Add(patience)), func() { s.expire(folded, asking) })
	}
}

func (s *Session) answerExchange(nick string, shake fish.Handshake) {
	reply, err := answerTo(shake)
	if err != nil {
		s.sink.Line(exchangeLine(nick, nick+" sent a key that cannot be used. No Blowfish key was exchanged."))
		return
	}
	if s.hush(nick, reply.finish) != nil {
		return
	}
	folded := domain.Fold(nick)
	s.exchanged(nick, reply.secret, reply.cbc, func() bool {
		kept, keyed := s.ciphers.keys[folded]
		return !keyed || kept.key.Exchanged
	})
}

func (s *Session) finishExchange(folded string, asking *exchange, shake fish.Handshake) {
	secret, agreed, err := asking.offer.Secret(shake.Public)
	if err == nil && agreed {
		s.exchanged(asking.nick, secret, shake.CBC, func() bool { return !asking.given && s.forgetLocked(folded, asking) })
		return
	}
	var next *fish.Exchange
	if err == nil && !asking.again {
		next, _ = fish.NewExchange()
	}
	s.mu.Lock()
	gone := asking.given || !s.forgetLocked(folded, asking)
	var retry *exchange
	if !gone && next != nil {
		retry, _ = s.askLocked(asking.nick, next, true)
	}
	s.mu.Unlock()
	switch {
	case gone:
	case err != nil:
		s.sink.Line(exchangeLine(asking.nick, asking.nick+" sent a key that cannot be used. No Blowfish key was exchanged."))
	case retry == nil || s.ask(retry) != nil:
		s.sink.Line(exchangeLine(asking.nick, "The key exchange with "+asking.nick+" did not end in a key both sides share. /keyx "+asking.nick+" starts it again."))
	}
}

func (s *Session) exchanged(nick, secret string, cbc bool, allowed func() bool) {
	key := domain.CipherKey{Secret: secret, Mode: domain.CipherECB, Exchanged: true}
	if cbc {
		key.Mode = domain.CipherCBC
	}
	cipher, err := cipherOf(key)
	if err != nil {
		return
	}
	s.mu.Lock()
	if !allowed() {
		s.mu.Unlock()
		return
	}
	s.ciphers.keys[domain.Fold(nick)] = held{key: key, cipher: cipher}
	s.mu.Unlock()
	line := exchangeLine(nick, "Exchanged a Blowfish key with "+nick+" ("+strings.ToUpper(string(key.Mode))+"). What you send here is encrypted now. The exchange cannot prove who is on the other side.")
	line.Key = &key
	s.sink.Line(line)
}
