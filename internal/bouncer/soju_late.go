package bouncer

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const lateMargin = 10 * time.Minute

// fetchLate brings the messages that soju saved and never sent here. It can
// run as often as needed, because it only adds what is missing.
func (w *sojuMove) fetchLate(ctx context.Context) error {
	work := &sojuImport{bouncer: w.bouncer, network: w.network}
	if _, _, err := work.live(); err != nil {
		return err
	}
	err := work.open(ctx)
	if errors.Is(err, ircconn.ErrNoHistory) {
		return nil
	}
	if err != nil {
		return err
	}
	defer work.old.Close()
	chats, complete, err := work.old.List(ctx)
	if errors.Is(err, ircconn.ErrNoHistory) {
		return nil
	}
	if err != nil {
		return err
	}
	if !complete {
		w.log.Warn().Int("chats", len(chats)).Msg("soju did not list all of its chats")
	}
	begun := time.Now()
	if w.move.Begun != 0 {
		begun = time.UnixMilli(int64(w.move.Begun))
	}
	for _, chat := range chats {
		if err := w.fetchLateChat(ctx, work, chat, begun); err != nil {
			return err
		}
	}
	return nil
}

func (w *sojuMove) fetchLateChat(ctx context.Context, work *sojuImport, chat ircconn.OldChat, begun time.Time) error {
	since, err := perform(ctx, w.bouncer, func(ctx context.Context) (domain.UnixMilli, error) { return w.arrivedUntil(ctx, chat.Name, begun) })
	if err != nil {
		return err
	}
	if chat.Latest != 0 && chat.Latest < since {
		return nil
	}
	through, err := ircconn.Since(since)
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
		if len(page.Lines) > 0 {
			if err := session.CaughtUp(ctx, generation); err != nil {
				return err
			}
		}
		ready := slices.Concat(waiting, slices.DeleteFunc(page.Lines, session.Ignores))
		waiting = nil
		if !last {
			ready, waiting = beforeLastSecond(ready)
		}
		if len(ready) > 0 {
			page.Lines = ready
			if _, err := w.bouncer.moveStep(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, w.addLate(ctx, page) }); err != nil {
				return err
			}
		}
		if last {
			return nil
		}
		through = page.Through
	}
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

func (w *sojuMove) arrivedUntil(ctx context.Context, chat string, begun time.Time) (domain.UnixMilli, error) {
	since := domain.UnixMilli(begun.UnixMilli())
	room, err := w.roomOf(ctx, ircconn.OldPage{Name: chat})
	if err != nil {
		return 0, err
	}
	if room.ID != 0 {
		newest, err := w.bouncer.reader.Newest(ctx, room.ID)
		if err != nil {
			return 0, err
		}
		if newest != 0 {
			since = min(since, newest)
		}
	}
	return since - domain.UnixMilli(lateMargin.Milliseconds()), nil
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

func (w *sojuMove) addLate(ctx context.Context, page ircconn.OldPage) error {
	b := w.bouncer
	running, err := w.unchanged()
	if err != nil {
		return err
	}
	room, err := w.roomOf(ctx, page)
	if err != nil {
		return err
	}
	if _, deleted := running.deleted[domain.Fold(room.Name)]; deleted || room.Kind == domain.BufferServer {
		return nil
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
		return err
	}
	for _, answer := range confirmed {
		if err := b.confirm(ctx, answer.Message, answer.Draft.Time, answer.Draft.MsgID); err != nil {
			return err
		}
	}
	if len(missing) == 0 {
		return nil
	}
	w.log.Info().Str("chat", room.Name).Int("messages", len(missing)).Msg("added messages that soju had not sent")
	return w.append(ctx, running, room, missing)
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
