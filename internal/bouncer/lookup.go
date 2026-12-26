package bouncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	listShown   = 50
	maxIgnored  = 200
	unanswered  = "The server did not answer in time."
	inTheServer = " is in the server buffer."
)

func aside(line ircconn.Line) ircconn.Line {
	prefix := line.Target + ": "
	if line.Style != nil {
		line.Style = append([]domain.Span{{Text: prefix}}, line.Style...)
	}
	line.Aside = line.Target
	line.Target, line.Text = "", prefix+line.Text
	return line
}

func (b *Bouncer) tell(ctx context.Context, id domain.NetworkID, from string, texts []string) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		running, err := b.running(id)
		if err != nil {
			return struct{}{}, err
		}
		drafts := make([]history.Draft, 0, len(texts))
		for _, text := range texts {
			line := ircconn.Line{Kind: domain.KindNotice, Nick: from, Text: text, Time: time.Now(), Quiet: true}
			draft, err := b.draft(ctx, running, line, "", 0, nil)
			if err != nil {
				return struct{}{}, err
			}
			drafts = append(drafts, draft)
		}
		_, err = b.appendLines(ctx, drafts)
		return struct{}{}, err
	})
	return err
}

func (b *Bouncer) whois(ctx context.Context, buffer domain.Buffer, nick string) (string, error) {
	session, err := b.sessionOf(buffer.Network)
	if err != nil {
		return "", err
	}
	found, err := session.Whois(ctx, nick)
	if errors.Is(err, ircconn.ErrUnanswered) {
		return unanswered, nil
	}
	if err = b.offline(err); err != nil {
		return "", err
	}
	if err := b.tell(ctx, buffer.Network, found.Server, whoisLines(found)); err != nil || buffer.Kind == domain.BufferServer {
		return "", err
	}
	return "The answer" + inTheServer, nil
}

func whoisLines(found ircconn.Whois) []string {
	lines := make([]string, 0, len(found.Replies))
	for _, reply := range found.Replies {
		params := reply.Params
		if len(params) == 0 {
			continue
		}
		last := params[len(params)-1]
		line := strings.TrimSpace(last + " " + strings.Join(params[:len(params)-1], " "))
		switch {
		case reply.Code == "311" && len(params) >= 4:
			line = fmt.Sprintf("is %s@%s (%s)", params[0], params[1], last)
		case reply.Code == "312" && len(params) >= 2:
			line = fmt.Sprintf("is connected to %s (%s)", params[0], last)
		case reply.Code == "319":
			line = "is in " + strings.Join(strings.Fields(last), ", ")
		case reply.Code == "330" && len(params) >= 2:
			line = "is signed in as " + params[0]
		case reply.Code == "301":
			line = "is away: " + last
		case reply.Code == "317" && len(params) >= 2:
			line = idleLine(params)
		}
		lines = append(lines, ircconn.Plain(found.Nick+" "+line))
	}
	return lines
}

func idleLine(params []string) string {
	seconds, _ := strconv.ParseInt(params[0], 10, 64)
	line := "has been idle for " + spell(time.Duration(seconds)*time.Second)
	if signOn, err := strconv.ParseInt(params[1], 10, 64); err == nil && len(params) >= 3 && signOn > 0 {
		line += ", connected since " + time.Unix(signOn, 0).UTC().Format("2 January 2006 15:04 UTC")
	}
	return line
}

func spell(idle time.Duration) string {
	count := func(amount int64, unit string) string {
		if amount == 1 {
			return "1 " + unit
		}
		return strconv.FormatInt(amount, 10) + " " + unit + "s"
	}
	switch {
	case idle < time.Minute:
		return count(int64(idle/time.Second), "second")
	case idle < time.Hour:
		return count(int64(idle/time.Minute), "minute")
	case idle < 48*time.Hour:
		return count(int64(idle/time.Hour), "hour")
	}
	return count(int64(idle/(24*time.Hour)), "day")
}

func (b *Bouncer) list(ctx context.Context, buffer domain.Buffer, pattern string) (string, error) {
	session, err := b.sessionOf(buffer.Network)
	if err != nil {
		return "", err
	}
	listing, err := session.List(ctx, pattern, listShown)
	if errors.Is(err, ircconn.ErrUnanswered) {
		return unanswered, nil
	}
	if err = b.offline(err); err != nil {
		return "", err
	}
	if listing.Total == 0 {
		if pattern == "" {
			return "The server lists no channels.", nil
		}
		return "No channel matches " + pattern + ".", nil
	}
	if err := b.tell(ctx, buffer.Network, listing.Server, listLines(listing)); err != nil || buffer.Kind == domain.BufferServer {
		return "", err
	}
	return "The channel list" + inTheServer, nil
}

func listLines(listing ircconn.Listing) []string {
	shown := len(listing.Channels)
	head := strconv.Itoa(shown) + " channels:"
	switch {
	case !listing.Complete:
		head = fmt.Sprintf("The server did not finish its list in time. The %d largest channels that arrived:", shown)
	case listing.Total > shown:
		head = fmt.Sprintf("The %d largest of %d channels. For others, add a pattern, such as /list *linux*.", shown, listing.Total)
	case shown == 1:
		head = "1 channel:"
	}
	lines := make([]string, 0, shown+1)
	lines = append(lines, head)
	for _, channel := range listing.Channels {
		line := fmt.Sprintf("%s (%d)", channel.Name, channel.People)
		if topic := strings.TrimSpace(channel.Topic); topic != "" {
			line += ": " + topic
		}
		lines = append(lines, line)
	}
	return lines
}

func (b *Bouncer) rename(ctx context.Context, id domain.NetworkID, nick string) (string, error) {
	session, done, err := b.speaker(id)
	if err != nil {
		return "", err
	}
	defer done()
	asked := nick
	nick, err = session.Rename(ctx, asked)
	if errors.Is(err, ircconn.ErrUnanswered) {
		return unanswered, nil
	}
	if err = b.offline(err); err != nil {
		return "", err
	}
	_, err = perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		running, err := b.running(id)
		if err != nil {
			return struct{}{}, err
		}
		config := b.configOf(running)
		if config.Nick == nick {
			return struct{}{}, nil
		}
		config.Nick = nick
		return struct{}{}, b.save(ctx, running, config)
	})
	switch {
	case err != nil:
		return "You are " + nick + " now, but blabbrr could not save it, so it will ask for the old nick after a restart.", nil
	case nick != asked:
		return "The network shortened the nick to " + nick + ".", nil
	}
	return "", nil
}

func (b *Bouncer) away(ctx context.Context, id domain.NetworkID, message string) (string, error) {
	running, err := b.running(id)
	if err != nil {
		return "", err
	}
	waiting, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	select {
	case running.awaySlot <- struct{}{}:
		defer func() { <-running.awaySlot }()
	case <-waiting.Done():
		return "", fmt.Errorf("%w: Another away change is still under way", ErrRefused)
	case <-b.draining:
		return "", ErrStopped
	}
	session, err := b.sessionOf(id)
	if err != nil {
		return "", err
	}
	err = session.Away(ctx, message)
	if err != nil && !errors.Is(err, ircconn.ErrUnanswered) {
		return "", b.offline(err)
	}
	b.mu.Lock()
	running.applied = message
	changed := b.awayEventLocked(running, awayEvent{kind: awayManual, message: message})
	b.mu.Unlock()
	if changed {
		b.syncAway(running)
	}
	switch {
	case err != nil:
		return unanswered, nil
	case message == "":
		return "You are no longer marked as away.", nil
	}
	return "You are marked as away. Type /back when you return.", nil
}

func (b *Bouncer) ignore(ctx context.Context, id domain.NetworkID, mask string, add bool) (string, error) {
	return perform(ctx, b, func(ctx context.Context) (string, error) {
		running, err := b.running(id)
		if err != nil {
			return "", err
		}
		config := b.configOf(running)
		if mask == "" {
			if len(config.Ignored) == 0 {
				return "Nobody is ignored on this network.", nil
			}
			return "Ignored on this network: " + strings.Join(config.Ignored, ", ") + ".", nil
		}
		at := slices.IndexFunc(config.Ignored, func(each string) bool { return domain.Fold(each) == domain.Fold(mask) })
		note := "Ignoring " + mask + ". Their messages and notices on this network are dropped."
		switch {
		case add && at >= 0:
			return mask + " is already ignored.", nil
		case add && len(config.Ignored) >= maxIgnored:
			return "", fmt.Errorf("%w: the ignore list is full. Remove a mask with /unignore first", ErrInvalid)
		case add:
			config.Ignored = append(slices.Clone(config.Ignored), mask)
		case at < 0:
			return "", fmt.Errorf("%w: %s is not on the ignore list. Type /ignore to see the list", ErrInvalid, mask)
		default:
			config.Ignored = slices.Delete(slices.Clone(config.Ignored), at, at+1)
			note = "No longer ignoring " + mask + "."
		}
		if err := b.save(ctx, running, config); err != nil {
			return "", err
		}
		if session, err := b.sessionOf(id); err == nil {
			session.SetIgnored(config.Ignored)
		}
		return note, nil
	})
}
