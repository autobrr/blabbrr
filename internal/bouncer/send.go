package bouncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/replies"
)

type Sent struct {
	Messages []domain.Message
	Opened   domain.BufferID
	Note     string
}

func (b *Bouncer) Send(ctx context.Context, request SendRequest) (Sent, error) {
	if request.ClientTag == "" || len(request.ClientTag) > maxClientTagLength || strings.ContainsAny(request.ClientTag, "#*?[") {
		return Sent{}, fmt.Errorf("%w: a send needs a client tag", ErrInvalid)
	}
	if strings.TrimSpace(request.Text) == "" || len(request.Text) > maxTextLength {
		return Sent{}, fmt.Errorf("%w: the text is empty or too long", ErrInvalid)
	}
	flight := b.sends.DoChan(request.ClientTag, func() (any, error) {
		sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
		defer cancel()
		return b.send(sendCtx, request)
	})
	select {
	case result := <-flight:
		sent, _ := result.Val.(Sent)
		return sent, result.Err
	case <-ctx.Done():
		return Sent{}, ctx.Err()
	}
}

func (b *Bouncer) send(ctx context.Context, request SendRequest) (Sent, error) {
	if already, err := b.reader.ByClientTag(ctx, request.ClientTag); err != nil || len(already) > 0 {
		return Sent{Messages: already}, err
	}
	if deleted, err := b.reader.DeletedClientTag(ctx, request.ClientTag); err != nil {
		return Sent{}, err
	} else if deleted {
		return Sent{}, fmt.Errorf("%w: this message was already sent in a conversation you deleted", ErrInvalid)
	}
	buffer, err := b.reader.BufferMeta(ctx, request.Buffer)
	if err != nil {
		return Sent{}, err
	}
	buffer, text, err := b.namedChannel(ctx, buffer, request.Text)
	if err != nil {
		return Sent{}, err
	}
	parsed, err := parseCommand(text, buffer)
	if err != nil {
		return Sent{}, err
	}
	if request.ReplyTo != 0 && (parsed.kind == commandSay || parsed.kind == commandAction) {
		if target, err := b.reader.Message(ctx, request.ReplyTo); err == nil && target.AudienceUnknown {
			return Sent{}, ErrAudienceUnknown
		}
	}
	if parsed.kind.speaks() {
		return afterMove(ctx, b, buffer.Network, b.options.Move.withDefaults().Hold, func() (Sent, error) { return b.run(ctx, request, buffer, parsed) })
	}
	return b.run(ctx, request, buffer, parsed)
}

func (b *Bouncer) run(ctx context.Context, request SendRequest, buffer domain.Buffer, parsed command) (Sent, error) {
	switch parsed.kind {
	case commandOpenQuery:
		opened, err := b.openQuery(ctx, buffer.Network, parsed.target)
		return Sent{Opened: opened}, err
	case commandCloseQuery:
		return Sent{}, b.closeQuery(ctx, buffer)
	case commandJoin:
		opened, err := b.joinChannels(ctx, buffer.Network, parsed.target, parsed.key, request.Follow)
		return Sent{Opened: opened}, err
	case commandPart:
		names := []string{parsed.target}
		if !parsed.here {
			names = slices.DeleteFunc(strings.Split(parsed.target, ","), func(name string) bool { return name == "" })
		}
		return Sent{}, b.partChannels(ctx, buffer.Network, names, parsed.text, request.ConfirmAutobrr)
	case commandModerate:
		moderated, err := b.moderateEach(ctx, buffer.Network, parsed.target, parsed.action)
		return Sent{Note: moderated.Note}, err
	case commandQuote:
		session, done, err := b.speaker(buffer.Network)
		if err != nil {
			return Sent{}, err
		}
		defer done()
		if err := session.Quote(ctx, parsed.text); err != nil {
			if errors.Is(err, ircconn.ErrOperatorPrompt) {
				return Sent{}, fmt.Errorf("%w: %w", ErrInvalid, err)
			}
			if errors.Is(err, ircconn.ErrTooLong) {
				return Sent{}, fmt.Errorf("%w: the command is too long for one IRC line", ErrInvalid)
			}
			return Sent{}, b.offline(err)
		}
		if buffer.Kind != domain.BufferServer {
			return Sent{Note: "Check the server buffer for replies."}, nil
		}
		return Sent{}, nil
	case commandMessage:
		messages, err := b.say(ctx, buffer.Network, parsed.target, parsed.text, ircconn.SayOptions{}, request.ClientTag, 0, withoutSecrets)
		sent := Sent{Messages: messages}
		if parsed.opens && len(messages) > 0 {
			sent.Opened = messages[0].Buffer
		}
		return sent, err
	case commandNotice:
		messages, err := b.say(ctx, buffer.Network, parsed.target, parsed.text, ircconn.SayOptions{Notice: true}, request.ClientTag, 0, withoutSecrets)
		sent := Sent{Messages: messages}
		if len(messages) > 0 && messages[0].Buffer != buffer.ID && !domain.IsChannelName(parsed.target) && !strings.Contains(parsed.target, "#") {
			sent.Note = "The notice is in the server buffer."
		}
		return sent, err
	case commandNick:
		note, err := b.rename(ctx, buffer.Network, parsed.target)
		return Sent{Note: note}, err
	case commandWhois:
		note, err := b.whois(ctx, buffer, parsed.target)
		return Sent{Note: note}, err
	case commandList:
		note, err := b.list(ctx, buffer, parsed.text)
		return Sent{Note: note}, err
	case commandAway:
		note, err := b.away(ctx, buffer.Network, parsed.text)
		return Sent{Note: note}, err
	case commandIgnore, commandUnignore:
		note, err := b.ignore(ctx, buffer.Network, parsed.target, parsed.kind == commandIgnore)
		return Sent{Note: note}, err
	case commandSay, commandAction:
	}
	options := ircconn.SayOptions{Action: parsed.kind == commandAction}
	text, recipient := parsed.text, buffer.Name
	if request.ReplyTo != 0 {
		session, err := b.sessionOf(buffer.Network)
		if err != nil {
			return Sent{}, err
		}
		target, err := b.reader.Message(ctx, request.ReplyTo)
		if err != nil {
			return Sent{}, err
		}
		if target.Buffer != buffer.ID {
			return Sent{}, fmt.Errorf("%w: the reply target is in another buffer", ErrInvalid)
		}
		said, audience := answered(target, buffer.Name, session.Ranks())
		recipient, options.Ranked = audience, audience != buffer.Name
		plan, err := b.planReply(ctx, target, said, request.Quote)
		if err != nil {
			return Sent{}, err
		}
		text = replies.Compose(said, plan.Quoted, text)
		if options.ReplyMsgID, err = b.reader.MsgID(ctx, target.ID); err != nil {
			return Sent{}, err
		}
	}
	messages, err := b.say(ctx, buffer.Network, recipient, text, options, request.ClientTag, request.ReplyTo, func(text string) string { return text })
	return Sent{Messages: messages}, err
}

func (b *Bouncer) sessionOf(id domain.NetworkID) (*ircconn.Session, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return sessionOn(b.networks[id])
}

func (b *Bouncer) offline(err error) error {
	if refused, ok := errors.AsType[ircconn.RefusedError](err); ok {
		if refused.Reason == "" {
			return ErrRefused
		}
		return fmt.Errorf("%w: %s", ErrRefused, refused.Reason)
	}
	switch {
	case errors.Is(err, ircconn.ErrOffline):
		return ErrOffline
	case errors.Is(err, ircconn.ErrRank):
		return fmt.Errorf("%w: the message you answer went to part of the channel, and the network no longer takes messages to that part, so your reply was not sent", ErrInvalid)
	case errors.Is(err, ircconn.ErrEmpty):
		return fmt.Errorf("%w: a raw line is one line of text", ErrInvalid)
	}
	return err
}

func (b *Bouncer) say(ctx context.Context, id domain.NetworkID, target, text string, options ircconn.SayOptions, clientTag string, replyTo domain.MessageID, kept func(string) string) ([]domain.Message, error) {
	session, done, err := b.speaker(id)
	if err != nil {
		return nil, err
	}
	defer done()
	var (
		stored   []domain.Message
		storeErr error
	)
	options.Sent = func(line ircconn.Line) func() (func(ircconn.Line), error) {
		if text := kept(line.Text); text != line.Text {
			line.Text, line.Style = text, nil
		}
		if options.Notice && !domain.IsChannelName(line.Target) {
			line = aside(line)
		}
		if replyTo == 0 && line.ReplyTo == "" {
			// A downstream IRC client named the message by its msgid.
			line.ReplyTo = options.ReplyMsgID
		}
		tag := lineTag(clientTag, len(stored))
		saved := enlist(context.WithoutCancel(ctx), b, operation{finish: true, network: id, line: &line}, func(ctx context.Context) (domain.Message, error) {
			message, err := b.ingest(ctx, id, line, tag, replyTo)
			b.sent(id, &line, err == nil)
			line.Settle(err == nil)
			return message, err
		})
		return func() (func(ircconn.Line), error) {
			var message domain.Message
			if message, storeErr = saved(); storeErr != nil {
				return nil, storeErr
			}
			stored = append(stored, message)
			return func(answer ircconn.Line) { b.answeredLate(context.WithoutCancel(ctx), message.ID, answer) }, nil
		}
	}
	_, sayErr := session.Say(ctx, target, text, options)
	switch {
	case storeErr != nil:
		return stored, storeErr
	case sayErr == nil:
		return stored, nil
	case len(stored) == 0:
		return nil, b.offline(sayErr)
	}
	if refused, ok := errors.AsType[ircconn.RefusedError](sayErr); ok && refused.Reason != "" {
		_, err := perform(ctx, b, func(ctx context.Context) (domain.Message, error) {
			return b.ingest(ctx, id, refused.Line(), "", 0)
		})
		if err != nil {
			return stored, err
		}
	}
	return stored, fmt.Errorf("%w: %w", ErrPartialSend, b.offline(sayErr))
}

func (b *Bouncer) answeredLate(ctx context.Context, id domain.MessageID, answer ircconn.Line) {
	err := b.enqueue(ctx, func(ctx context.Context) {
		var err error
		if answer.Refused {
			err = b.store.Refuse(ctx, id)
		} else {
			err = b.confirm(ctx, id, domain.UnixMilli(answer.Time.UnixMilli()), answer.MsgID)
		}
		if err != nil {
			b.log.Error().Err(err).Msg("could not save the late answer to a message")
		}
	})
	if err != nil {
		b.log.Debug().Err(err).Msg("dropped a late answer after shutdown")
	}
}

func (b *Bouncer) confirm(ctx context.Context, id domain.MessageID, at domain.UnixMilli, msgid string) error {
	message, err := b.store.Confirm(ctx, id, at, msgid)
	if errors.Is(err, history.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	b.hub.Publish(domain.MessagesRevised{Buffer: message.Buffer, Messages: []domain.Message{message}})
	return nil
}

var channelVerbs = []string{"topic", "t", "kick", "k", "kickban", "kb", "ban", "unban", "quiet", "unquiet", "op", "deop", "voice", "devoice"}

// namedChannel moves a command such as "/topic #other Hello" to the channel
// it names. A name the network has no channel for stays part of the text.
func (b *Bouncer) namedChannel(ctx context.Context, buffer domain.Buffer, text string) (domain.Buffer, string, error) {
	verb, rest, _ := strings.Cut(text, " ")
	name, rest, _ := strings.Cut(strings.TrimSpace(rest), " ")
	if !strings.HasPrefix(verb, "/") || !slices.Contains(channelVerbs, strings.ToLower(verb[1:])) || !domain.IsChannelName(name) {
		return buffer, text, nil
	}
	named, err := b.reader.BufferNamed(ctx, buffer.Network, name)
	if errors.Is(err, history.ErrNotFound) {
		return buffer, text, nil
	}
	if err != nil {
		return domain.Buffer{}, "", err
	}
	return named, verb + " " + rest, nil
}

func lineTag(clientTag string, index int) string {
	if index == 0 {
		return clientTag
	}
	return clientTag + "#" + strconv.Itoa(index+1)
}

var (
	ErrOperatorTLS     = ircconn.ErrOperatorTLS
	ErrOperatorPending = ircconn.ErrOperatorPending
)

func (b *Bouncer) SignInOperator(ctx context.Context, id domain.NetworkID, connection, name, password string) error {
	session, err := b.sessionOf(id)
	if err != nil {
		return err
	}
	err = session.SignInOperator(ctx, connection, name, password)
	switch {
	case errors.Is(err, ircconn.ErrOperatorInput):
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	case errors.Is(err, ircconn.ErrUnanswered):
		return context.DeadlineExceeded
	default:
		return b.offline(err)
	}
}
