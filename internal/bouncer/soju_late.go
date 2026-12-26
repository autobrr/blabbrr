package bouncer

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const lateMargin = domain.UnixMilli(10 * 60_000)

// fetchLate brings the messages that soju saved and never sent here. It can
// run as often as needed, because it only adds what is missing. It goes through
// every chat until the pause. After that only the chats that soju saved to
// since then are left, so that a long list of old chats does not prolong the
// pause. newest is the time of soju's newest message, by soju's own clock.
func (w *sojuMove) fetchLate(ctx context.Context) (newest domain.UnixMilli, err error) {
	work := &sojuImport{bouncer: w.bouncer, network: w.network}
	if _, _, err := work.live(); err != nil {
		return 0, err
	}
	err = work.open(ctx)
	if errors.Is(err, ircconn.ErrNoHistory) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer work.old.Close()
	chats, complete, err := work.old.List(ctx)
	if errors.Is(err, ircconn.ErrNoHistory) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !complete {
		w.log.Warn().Int("chats", len(chats)).Msg("soju did not list all of its chats")
	}
	for _, chat := range chats {
		newest = max(newest, chat.Latest)
	}
	checked := cmp.Or(w.move.Begun, newest, domain.UnixMilli(time.Now().UnixMilli()))
	var earliest domain.UnixMilli
	if !w.plan.OldMessages {
		if earliest, err = w.bouncer.reader.Oldest(ctx, w.network); err != nil {
			return 0, err
		}
		earliest = cmp.Or(earliest, checked+1)
	}
	for _, chat := range chats {
		if w.move.Begun != 0 && chat.Latest != 0 && chat.Latest < checked-lateMargin {
			continue
		}
		if err := w.fetchLateChat(ctx, work, chat, checked, earliest); err != nil {
			return 0, err
		}
	}
	return newest, nil
}

func (w *sojuMove) fetchLateChat(ctx context.Context, work *sojuImport, chat ircconn.OldChat, checked, earliest domain.UnixMilli) error {
	since, err := perform(ctx, w.bouncer, func(ctx context.Context) (domain.UnixMilli, error) { return w.arrivedUntil(ctx, chat, checked) })
	if err != nil {
		return err
	}
	since = max(since-lateMargin, earliest)
	through, err := ircconn.Since(since-since%1000, chat.Latest)
	if err != nil {
		return err
	}
	for waiting := []ircconn.Line(nil); ; {
		session, generation, err := work.live()
		if err != nil {
			return err
		}
		page, err := work.old.Page(ctx, chat.Name, through)
		if err != nil {
			return err
		}
		if page.Skipped {
			w.log.Warn().Str("chat", chat.Name).Msg("soju holds more messages from one second than it can hand out, so some of them stay there")
		}
		last := page.Through == through
		ready := slices.Concat(waiting, slices.DeleteFunc(page.Lines, session.Ignores))
		waiting = nil
		if !last {
			ready, waiting = beforeLastSecond(ready)
		}
		if len(ready) > 0 {
			page.Lines = ready
			if err := w.addPage(ctx, page, func() error { return session.CaughtUp(ctx, generation) }); err != nil {
				return err
			}
		}
		if last {
			return nil
		}
		through = page.Through
	}
}

// addPage adds what is missing, but only once the messages that soju sent
// before the page are saved. Most pages miss nothing and need no wait.
func (w *sojuMove) addPage(ctx context.Context, page ircconn.OldPage, caughtUp func() error) error {
	add := func(certain bool) (bool, error) {
		return w.bouncer.moveStep(ctx, func(ctx context.Context) (bool, error) { return w.addLate(ctx, page, certain) })
	}
	if done, err := add(false); done || err != nil {
		return err
	}
	if err := caughtUp(); err != nil {
		return err
	}
	_, err := add(true)
	return err
}

// Text logs only have whole seconds, so a second is compared as a whole.
func beforeLastSecond(lines []ircconn.Line) (before, last []ircconn.Line) {
	if len(lines) == 0 {
		return nil, nil
	}
	second := lines[len(lines)-1].Time.Unix()
	cut := slices.IndexFunc(lines, func(line ircconn.Line) bool { return line.Time.Unix() == second })
	return lines[:cut:cut], slices.Clone(lines[cut:])
}

func (w *sojuMove) arrivedUntil(ctx context.Context, chat ircconn.OldChat, checked domain.UnixMilli) (domain.UnixMilli, error) {
	room, err := w.roomOf(ctx, ircconn.OldPage{Name: chat.Name})
	if err != nil {
		return 0, err
	}
	var saved domain.UnixMilli
	if room.ID != 0 {
		if saved, err = w.bouncer.reader.Newest(ctx, room.ID); err != nil {
			return 0, err
		}
	}
	return min(checked, cmp.Or(saved, checked), cmp.Or(chat.Latest, checked)), nil
}

func (w *sojuMove) roomOf(ctx context.Context, page ircconn.OldPage) (domain.Buffer, error) {
	running, err := w.unchanged()
	if err != nil {
		return domain.Buffer{}, err
	}
	name, kind := running.nameOf(page), domain.BufferQuery
	if domain.IsChannelName(name) {
		kind = domain.BufferChannel
	}
	room, err := w.bouncer.reader.BufferNamed(ctx, w.network, name)
	if errors.Is(err, history.ErrNotFound) {
		return domain.Buffer{Network: w.network, Name: name, Kind: kind}, nil
	}
	return room, err
}

func (w *sojuMove) addLate(ctx context.Context, page ircconn.OldPage, certain bool) (done bool, err error) {
	b := w.bouncer
	running, err := w.unchanged()
	if err != nil {
		return false, err
	}
	room, err := w.roomOf(ctx, page)
	if err != nil {
		return false, err
	}
	if _, deleted := running.deleted[domain.Fold(room.Name)]; deleted || room.Kind == domain.BufferServer {
		return true, nil
	}
	ownNick := b.statusOf(running).Nick
	drafts := make([]history.Draft, 0, len(page.Lines))
	for _, line := range page.Lines {
		draft := b.oldDraft(room.ID, room.Kind, line, ownNick)
		said := line
		said.Text = line.Text[draft.Cut:]
		if draft.Reply = replyTarget(said, room.Kind, 0); draft.Reply.Lead > 0 {
			draft.Reply.Lead += draft.Cut
		}
		drafts = append(drafts, draft)
	}
	missing, confirmed, err := b.reader.Late(ctx, room, drafts)
	if err != nil {
		return false, err
	}
	if !certain && len(missing)+len(confirmed) > 0 {
		return false, nil
	}
	for _, answer := range confirmed {
		if err := b.confirm(ctx, answer.Message, answer.Draft.Time, answer.Draft.MsgID); err != nil {
			return false, err
		}
	}
	if len(missing) == 0 {
		return true, nil
	}
	w.log.Info().Str("chat", room.Name).Int("messages", len(missing)).Msg("added messages that soju had not sent")
	return true, w.append(ctx, running, room, missing)
}

func (w *sojuMove) append(ctx context.Context, running *network, room domain.Buffer, missing []history.Draft) error {
	b := w.bouncer
	spoken := missing
	if room.Kind == domain.BufferQuery {
		spoken = nil
		for _, draft := range missing {
			if draft.Kind != domain.KindNotice {
				spoken = append(spoken, draft)
				continue
			}
			if err := w.appendNotice(ctx, running, room.Name, draft); err != nil {
				return err
			}
		}
	}
	if len(spoken) == 0 {
		return nil
	}
	room, err := w.roomFor(ctx, running, room)
	if err != nil {
		return err
	}
	for i := range spoken {
		spoken[i].Buffer = room.ID
		spoken[i].Highlight = spoken[i].Highlight && !room.Closed
	}
	stored, err := b.appendLines(ctx, spoken)
	if err != nil || !room.Closed {
		return err
	}
	state, err := b.store.SetRead(ctx, room.ID, domain.ReadChange{UpTo: stored[len(stored)-1].ID})
	if err != nil {
		return err
	}
	b.hub.Publish(domain.ReadChanged{State: state})
	return nil
}

// Notices between people go to the server buffer, the way live ones do.
func (w *sojuMove) appendNotice(ctx context.Context, running *network, with string, draft history.Draft) error {
	line := ircconn.Line{Target: with, Kind: draft.Kind, Nick: draft.Nick, Text: draft.Text, Style: draft.Style, Time: time.UnixMilli(int64(draft.Time)), Self: draft.Self,
		MsgID: draft.MsgID, User: draft.Origin.User, Account: draft.Origin.Account, Command: draft.Origin.Command, ReplyTo: draft.Origin.ReplyTo}
	if line.Self {
		line = aside(line)
	}
	line.Target = ""
	placed, err := w.bouncer.draft(ctx, running, line, 0, nil)
	if err != nil {
		return err
	}
	_, err = w.bouncer.appendLines(ctx, []history.Draft{placed})
	return err
}

// roomFor opens a private chat that has news. A channel that nobody opened here stays hidden.
func (w *sojuMove) roomFor(ctx context.Context, running *network, room domain.Buffer) (domain.Buffer, error) {
	b, channel := w.bouncer, room.Kind == domain.BufferChannel
	if room.ID != 0 && (channel || !room.Closed) {
		return room, nil
	}
	if room.ID == 0 {
		var err error
		if room, _, err = b.store.EnsureBuffer(ctx, w.network, room.Name, room.Kind, false); err != nil {
			return room, err
		}
	}
	room, err := b.store.SetBufferClosed(ctx, room.ID, channel)
	if err != nil {
		return room, err
	}
	if !channel {
		running.buffers[domain.Fold(room.Name)] = room.ID
	}
	b.hub.Publish(domain.BufferChanged{Buffer: room})
	return room, nil
}
