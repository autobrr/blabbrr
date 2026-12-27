package bouncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/relays"
)

const (
	sojuHistoryClient = "blabbrr-history"
	sojuPatience      = 5 * time.Minute
	sojuRefusals      = 3
	sojuRetryFirst    = 250 * time.Millisecond
	sojuRetryLast     = 15 * time.Second
	sojuNews          = 500 * time.Millisecond
	sojuRecent        = 30 * 24 * time.Hour
	placingRest       = 4
)

type sojuImport struct {
	bouncer *Bouncer
	network domain.NetworkID
	old     *ircconn.OldChats
	source  string
	chat    string
	fetched map[domain.BufferID]history.BackfillPlace
	looked  bool
	moved   bool
	told    time.Time
}

func (b *Bouncer) BringOldMessages(ctx context.Context, id domain.NetworkID) (domain.SojuJob, error) {
	job, err := perform(ctx, b, func(ctx context.Context) (domain.SojuJob, error) {
		running, err := b.running(id)
		if err != nil {
			return domain.SojuJob{}, err
		}
		if _, _, soju := sojuBinding(b.configOf(running)); !soju {
			return domain.SojuJob{}, fmt.Errorf("%w: this network does not connect through soju", ErrInvalid)
		}
		move, err := b.reader.SojuMove(ctx, id)
		if err != nil && !errors.Is(err, history.ErrNotFound) {
			return domain.SojuJob{}, err
		}
		if err == nil && move.State.Active() || b.holds(running) {
			return domain.SojuJob{}, errMovingChange
		}
		if err := b.requireLiveSoju(running); err != nil {
			return domain.SojuJob{}, err
		}
		return b.store.QueueSojuJob(ctx, id)
	})
	if errors.Is(err, history.ErrNothingReserved) {
		return domain.SojuJob{}, errImportOffline
	}
	if err != nil {
		return domain.SojuJob{}, err
	}
	b.hub.Publish(domain.SojuJobChanged{Job: job})
	b.wakeSoju()
	return job, nil
}

var errImportOffline = fmt.Errorf("%w: old messages cannot be added to this network while blabbrr is running. Stop blabbrr and run blabbrr import-soju on the server", ErrInvalid)

func (b *Bouncer) wakeSoju() {
	select {
	case b.sojuWake <- struct{}{}:
	default:
	}
}

func (b *Bouncer) sojuJobEnded(ctx context.Context, network domain.NetworkID) error {
	job, err := b.reader.SojuJob(ctx, network)
	if errors.Is(err, history.ErrNotFound) {
		return nil
	}
	if err == nil && job.Active() {
		return fmt.Errorf("%w: old messages from soju are still arriving in this network. Wait until that finishes", ErrInvalid)
	}
	return err
}

func (b *Bouncer) runSojuJob(ctx context.Context, network domain.NetworkID) {
	work := &sojuImport{bouncer: b, network: network}
	log := b.log.With().Int64("network", int64(network)).Logger()
	since, wait, refused := time.Now(), sojuRetryFirst, 0
	for {
		work.moved = false
		err := work.run(ctx)
		if work.old != nil {
			work.old.Close()
			work.old = nil
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			log.Info().Msg("old messages from soju are in place")
			return
		}
		if _, gone := b.running(network); gone != nil {
			return
		}
		if work.moved || errors.Is(err, errSojuChanged) {
			since, wait, refused = time.Now(), sojuRetryFirst, 0
		}
		if errors.Is(err, ircconn.ErrHistoryFailed) {
			refused++
		}
		state, reason, final := work.ending(err)
		if final || refused >= sojuRefusals || time.Since(since) > b.sojuPatience() {
			log.Warn().Err(err).Str("chat", work.chat).Msg("stopped fetching old messages from soju")
			if err := work.end(ctx, state, reason); err != nil && ctx.Err() == nil {
				log.Error().Err(err).Msg("could not save how the fetch of old messages ended")
				if !rest(ctx, sojuRetryLast) {
					return
				}
			}
			return
		}
		log.Debug().Err(err).Str("chat", work.chat).Msg("could not go on with the old messages from soju yet")
		if !rest(ctx, wait) {
			return
		}
		wait = min(2*wait, sojuRetryLast)
	}
}

func (b *Bouncer) sojuPatience() time.Duration {
	if b.options.SojuPatience > 0 {
		return b.options.SojuPatience
	}
	return sojuPatience
}

func rest(ctx context.Context, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (w *sojuImport) ending(err error) (state domain.SojuState, reason string, final bool) {
	unread, isChat := errors.AsType[*ircconn.UnreadError](err)
	switch {
	case errors.Is(err, errCatchingUp) && isChat && errors.Is(err, ircconn.ErrHistoryFailed):
		return domain.SojuFailed, fmt.Sprintf("soju could not read the missed messages from %s, so blabbrr is still catching up. Check soju’s server logs and try again.", unread.Chat), false
	case errors.Is(err, errCatchingUp):
		return domain.SojuFailed, "blabbrr is still catching up with soju. Try again after the missing messages arrive.", false
	case errors.Is(err, ircconn.ErrNoHistory):
		return domain.SojuUnavailable, "No old messages were added because soju has none saved.", true
	case errors.Is(err, ircconn.ErrLoginRefused):
		return domain.SojuFailed, "soju rejected the username or password for this network. Update them in the network settings and try again.", true
	case errors.Is(err, errSojuOutdated):
		return domain.SojuFailed, upgradeSoju, true
	case errors.Is(err, errSojuLeft):
		return domain.SojuFailed, "This network no longer connects through soju.", true
	case errors.Is(err, errSojuDisabled):
		return domain.SojuFailed, "This network is disconnected. Connect it and try again.", true
	case errors.Is(err, history.ErrTooManyMessages):
		return domain.SojuFailed, "soju has more old messages than blabbrr can add to one network.", true
	case errors.Is(err, ircconn.ErrHistoryFailed) && w.chat != "":
		return domain.SojuFailed, fmt.Sprintf("soju could not read old messages from %s. Progress is saved. Check that soju can read them and try again.", w.chat), false
	case errors.Is(err, ircconn.ErrHistoryFailed):
		return domain.SojuFailed, "soju could not list chats with old messages. Check that soju can read them and try again.", false
	case errors.Is(err, ErrOffline), errors.Is(err, ircconn.ErrOffline):
		return domain.SojuFailed, "This network is not connected right now. Try again once it connects.", false
	case errors.Is(err, ircconn.ErrHistoryLost):
		return domain.SojuFailed, "The connection to soju dropped. Progress is saved. Check that soju is running and try again.", false
	}
	return domain.SojuFailed, "blabbrr could not reach soju. Check that soju is running and try again.", false
}

var (
	errSojuLeft     = errors.New("bouncer: the network left soju")
	errSojuDisabled = errors.New("bouncer: the network is turned off")
	errSojuChanged  = errors.New("bouncer: the network uses another soju network now")
	errCatchingUp   = errors.New("bouncer: what was missed before the sign-in is not saved yet")
)

func sourceOf(config domain.NetworkConfig) string {
	username, name, _ := sojuBinding(config)
	return sojuOrigin(SojuLogin{Address: config.Address, Username: username}, name)
}

func (w *sojuImport) end(ctx context.Context, state domain.SojuState, reason string) error {
	job, err := w.bouncer.store.SetSojuJob(ctx, w.network, state, reason)
	if err != nil {
		return err
	}
	w.told = time.Now()
	w.bouncer.hub.Publish(domain.SojuJobChanged{Job: job})
	return nil
}

func (w *sojuImport) tell(ctx context.Context) error {
	if time.Since(w.told) < sojuNews {
		return nil
	}
	job, err := w.bouncer.reader.SojuJob(ctx, w.network)
	if err != nil {
		return err
	}
	w.told = time.Now()
	w.bouncer.hub.Publish(domain.SojuJobChanged{Job: job})
	return nil
}

func (w *sojuImport) run(ctx context.Context) error {
	saved, err := w.bouncer.reader.Backfill(ctx, w.network)
	if err != nil {
		return err
	}
	job, err := w.bouncer.reader.SojuJob(ctx, w.network)
	if err != nil {
		return err
	}
	if saved.Stage == history.BackfillUnused || saved.Stage == history.BackfillFetching {
		if job.State != domain.SojuAdding {
			if err := w.fetch(ctx); err != nil {
				return err
			}
			if err := w.accept(ctx); err != nil {
				return err
			}
		}
		if err := w.settle(ctx); err != nil {
			return err
		}
	} else if err := w.end(ctx, domain.SojuAdding, ""); err != nil {
		return err
	}
	if err := w.place(ctx); err != nil {
		return err
	}
	return w.end(ctx, domain.SojuDone, "")
}

// accept takes everything that was fetched into the network, in one step with
// a last look at where it came from. An edit after this step is an edit of a
// network that already has its old messages.
func (w *sojuImport) accept(ctx context.Context) error {
	_, err := perform(ctx, w.bouncer, func(ctx context.Context) (struct{}, error) {
		if err := w.unchanged(); err != nil {
			return struct{}{}, err
		}
		return struct{}{}, w.end(ctx, domain.SojuAdding, "")
	})
	return err
}

func (w *sojuImport) unchanged() error {
	running, err := w.bouncer.running(w.network)
	if err != nil {
		return err
	}
	if sourceOf(w.bouncer.configOf(running)) != w.source {
		return errSojuChanged
	}
	return nil
}

func (w *sojuImport) settle(ctx context.Context) error {
	for {
		err := w.bouncer.store.SettleBackfill(ctx, w.network)
		if !errors.Is(err, history.ErrBackfillMoved) {
			return err
		}
	}
}

func (w *sojuImport) place(ctx context.Context) error {
	for {
		var spent time.Duration
		step, err := perform(ctx, w.bouncer, func(ctx context.Context) (history.BackfillStep, error) {
			began := time.Now()
			step, err := w.bouncer.store.PlaceBackfill(ctx, w.network)
			spent = time.Since(began)
			w.bouncer.publishRooms(ctx, step.Finished...)
			return step, err
		})
		if err != nil {
			return err
		}
		w.moved = true
		if step.Done {
			return nil
		}
		if err := w.tell(ctx); err != nil {
			return err
		}
		if !rest(ctx, placingRest*spent) {
			return ctx.Err()
		}
	}
}

func (w *sojuImport) fetch(ctx context.Context) error {
	_, generation, err := w.live()
	if err != nil {
		return err
	}
	job, err := w.bouncer.reader.SojuJob(ctx, w.network)
	if err != nil {
		return err
	}
	if job.State != domain.SojuFetching {
		if err := w.end(ctx, domain.SojuFetching, ""); err != nil {
			return err
		}
	}
	// soju, or a proxy before it, can allow one connection next to the live one,
	// and the catch-up needs it first.
	if err := w.bouncer.awaitCatchUp(ctx, w.network, generation); err != nil {
		return err
	}
	if err := w.open(ctx); err != nil {
		return err
	}
	if w.old.Outdated() {
		return errSojuOutdated
	}
	if _, err := perform(ctx, w.bouncer, func(ctx context.Context) (struct{}, error) {
		if err := w.unchanged(); err != nil {
			return struct{}{}, err
		}
		saved := w.bouncer.place(ctx, nil)
		empty, err := w.bouncer.store.FetchSojuFrom(ctx, w.network, w.source)
		w.bouncer.publishRemoval(w.network, saved, empty...)
		return struct{}{}, err
	}); err != nil {
		return err
	}
	saved, err := w.bouncer.reader.Backfill(ctx, w.network)
	if err != nil {
		return err
	}
	w.fetched = saved.Fetched
	if job, err = w.bouncer.reader.SojuJob(ctx, w.network); err != nil {
		return err
	}
	w.chat = ""
	if !job.Listed {
		if err := w.list(ctx); err != nil {
			return err
		}
	}
	chats, err := w.bouncer.reader.SojuChats(ctx, w.network)
	if err != nil {
		return err
	}
	for _, chat := range chats {
		w.chat = chat.Name
		if err := w.fetchChat(ctx, chat); err != nil {
			return err
		}
		if err := w.bouncer.store.FinishSojuChat(ctx, w.network, chat.Name); err != nil {
			return err
		}
		w.moved = true
		if err := w.tell(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (w *sojuImport) live() (*ircconn.Session, uint64, error) {
	running, err := w.bouncer.running(w.network)
	if err != nil {
		return nil, 0, err
	}
	config := w.bouncer.configOf(running)
	if _, _, soju := sojuBinding(config); !soju {
		return nil, 0, errSojuLeft
	}
	if config.Disabled {
		return nil, 0, errSojuDisabled
	}
	if w.old != nil && sourceOf(config) != w.source {
		return nil, 0, errSojuChanged
	}
	w.bouncer.mu.RLock()
	session := running.session
	w.bouncer.mu.RUnlock()
	if session == nil {
		return nil, 0, ErrOffline
	}
	generation := session.Generation()
	if generation == 0 {
		return nil, 0, ErrOffline
	}
	return session, generation, nil
}

func (w *sojuImport) open(ctx context.Context) error {
	running, err := w.bouncer.running(w.network)
	if err != nil {
		return err
	}
	config := w.bouncer.configOf(running)
	w.source = sourceOf(config)
	w.old, err = ircconn.OpenOldChats(ctx, historyLogin(config, w.bouncer.statusOf(running).Nick))
	return err
}

func historyLogin(config domain.NetworkConfig, nick string) ircconn.HistoryLogin {
	return sojuLoginAs(config, nick, sojuHistoryClient)
}

func (b *Bouncer) sojuLogin(running *network, client string) ircconn.HistoryLogin {
	return sojuLoginAs(b.configOf(running), b.statusOf(running).Nick, client)
}

func sojuLoginAs(config domain.NetworkConfig, nick, client string) ircconn.HistoryLogin {
	username, name, _ := sojuBinding(config)
	return ircconn.HistoryLogin{
		Pins:     config.Pins,
		Address:  config.Address,
		TLS:      config.TLS,
		Account:  sojuAccount(username, name) + "@" + client,
		Password: config.Secrets.AccountPassword,
		Nick:     nick,
		Network:  name,
	}
}

func (w *sojuImport) list(ctx context.Context) error {
	listed, complete, err := w.old.List(ctx)
	if err != nil {
		return err
	}
	chats := make([]history.SojuChat, 0, len(listed))
	for _, chat := range listed {
		chats = append(chats, history.SojuChat{Name: chat.Name, Latest: chat.Latest})
	}
	if !complete {
		w.bouncer.log.Warn().Int64("network", int64(w.network)).Int("chats", len(chats)).Msg("soju did not list all of its chats")
	}
	return w.bouncer.store.ListSojuChats(ctx, w.network, chats, !complete)
}

func (w *sojuImport) fetchChat(ctx context.Context, chat history.SojuChat) error {
	through, complete := w.reached(chat)
	for !complete {
		session, generation, err := w.live()
		if err != nil {
			return err
		}
		page, err := w.old.Page(ctx, chat.Name, through)
		if err != nil {
			return err
		}
		if page.Skipped {
			w.bouncer.log.Warn().Int64("network", int64(w.network)).Str("chat", chat.Name).Msg("soju can have more messages from one second than it hands out, so some of them can be missing")
			if err := w.bouncer.store.MissSojuMessages(ctx, w.network); err != nil {
				return err
			}
		}
		if len(page.Lines) > 0 {
			if err := w.bouncer.awaitCatchUp(ctx, w.network, generation); err != nil {
				return err
			}
			if err := session.CaughtUp(ctx, generation); err != nil {
				return err
			}
		}
		page.Lines = slices.DeleteFunc(page.Lines, session.Ignores)
		if err := w.fillGaps(ctx, generation, page); err != nil {
			return err
		}
		if chat.Buffer != 0 || len(page.Lines) > 0 {
			chat.Buffer, err = perform(ctx, w.bouncer, func(ctx context.Context) (domain.BufferID, error) { return w.stage(ctx, chat, page) })
		}
		if errors.Is(err, history.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if chat.Buffer == 0 {
			if page.Through == through {
				return nil
			}
			through = page.Through
			continue
		}
		through, complete = w.reached(chat)
		w.moved = true
		if err := w.tell(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (w *sojuImport) fillGaps(ctx context.Context, registration uint64, page ircconn.OldPage) error {
	if w.looked {
		return nil
	}
	looks, err := w.bouncer.looksAgain(ctx, w.network, registration, page)
	if err != nil || !looks {
		return err
	}
	w.looked = true
	return w.bouncer.awaitCatchUp(ctx, w.network, registration)
}

// Two chats of soju can share one conversation here, such as nick[a] and
// nick{a}, so the place names the chat it belongs to.
func (w *sojuImport) reached(chat history.SojuChat) (through string, complete bool) {
	place := w.fetched[chat.Buffer]
	name, through, _ := strings.Cut(place.Through, " ")
	if name != chat.Name {
		return "", false
	}
	return through, place.Complete
}

// stage saves a page for later. A chat gets its conversation with its first
// message, so it returns none while there is nothing to save.
func (w *sojuImport) stage(ctx context.Context, chat history.SojuChat, page ircconn.OldPage) (domain.BufferID, error) {
	b := w.bouncer
	running, err := b.running(w.network)
	if err != nil {
		return 0, err
	}
	if sourceOf(b.configOf(running)) != w.source {
		return 0, errSojuChanged
	}
	kind := domain.BufferQuery
	if domain.IsChannelName(chat.Name) {
		kind = domain.BufferChannel
	}
	name, err := b.nameOf(ctx, running, page)
	if err != nil {
		return 0, err
	}
	if running.catchUp.deletedOld(name, &page) {
		if err := b.store.MissSojuMessages(ctx, w.network); err != nil {
			return 0, err
		}
	}
	if chat.Buffer == 0 {
		if len(page.Lines) == 0 {
			return 0, nil
		}
		if running.leaving[domain.Fold(name)].deleted {
			return 0, history.ErrNotFound
		}
		reveal := kind == domain.BufferQuery && chat.Latest > domain.UnixMilli(time.Now().Add(-sojuRecent).UnixMilli())
		if chat.Buffer, err = b.store.BindSojuChat(ctx, w.network, chat.Name, history.BufferDraft{Name: name, Kind: kind}, reveal); err != nil {
			return 0, err
		}
	}
	if kind == domain.BufferChannel {
		b.judgeOld(ctx, chat.Buffer, page)
	}
	staged := history.BackfillPage{Buffer: chat.Buffer, After: w.fetched[chat.Buffer], Through: chat.Name + " " + page.Through, Lines: make([]history.Draft, 0, len(page.Lines))}
	ownNick := b.statusOf(running).Nick
	for _, line := range page.Lines {
		staged.Lines = append(staged.Lines, b.oldDraft(chat.Buffer, kind, line, ownNick))
	}
	if err := b.store.StageBackfill(ctx, w.network, staged); err != nil {
		return 0, err
	}
	w.fetched[chat.Buffer] = staged.Place()
	return chat.Buffer, nil
}

// nameOf finds the conversation that a page belongs to. Text logs name their
// files without slashes, so #a/b and #a-b share one. What it has belongs to the
// channel that you are in. A channel that you just deleted does not count, even
// if soju is still in it. A message from there then shows in the other one.
func (b *Bouncer) nameOf(ctx context.Context, running *network, page ircconn.OldPage) (string, error) {
	if !fromFiles(page.Lines) || !strings.Contains(ircconn.FileName(page.Name), "-") {
		return page.Name, nil
	}
	channel := domain.IsChannelName(page.Name)
	same := func(name string) bool {
		return ircconn.SameChat(name, page.Name) || channel && ircconn.SameFile(name, page.Name)
	}
	channels := b.configOf(running).Channels
	if slices.ContainsFunc(channels, sameChannel(page.Name)) {
		return page.Name, nil
	}
	for _, joined := range channels {
		if same(joined.Name) {
			return joined.Name, nil
		}
	}
	chats, err := b.reader.SavedChats(ctx, running.id)
	if err != nil {
		return "", err
	}
	chats = slices.DeleteFunc(chats, func(chat history.SavedChat) bool { return !same(chat.Name) })
	own := slices.IndexFunc(chats, func(chat history.SavedChat) bool { return domain.Fold(chat.Name) == domain.Fold(page.Name) })
	open := func(chat history.SavedChat) bool { return !chat.Closed && !running.catchUp.justDeleted(chat.Name) }
	if own >= 0 && (!channel || open(chats[own])) {
		return page.Name, nil
	}
	other := slices.IndexFunc(chats, open)
	switch {
	case other >= 0:
		return chats[other].Name, nil
	case own >= 0 || len(chats) == 0:
		return page.Name, nil
	}
	return chats[0].Name, nil
}

func (b *Bouncer) judgeOld(ctx context.Context, buffer domain.BufferID, page ircconn.OldPage) {
	said := make(map[string][]string)
	for _, line := range slices.Backward(page.Lines) {
		if nick := domain.Fold(line.Nick); !line.Self && line.Kind == domain.KindMessage && len(said[nick]) < judgedLines {
			said[nick] = append(said[nick], line.Text)
		}
	}
	for nick, texts := range said {
		key := relayKey{buffer: buffer, nick: nick}
		if _, judged := b.relays[key]; judged || strings.Contains(domain.Fold(page.Name), "announce") {
			continue
		}
		slices.Reverse(texts)
		if shape, ok := relays.Judge(texts); ok {
			if err := b.saveRelay(ctx, key, nick, relayVerdict{shape: shape}); err != nil {
				b.log.Error().Err(err).Str("nick", nick).Msg("could not remember a relay; its old lines show under its own name")
			}
		}
	}
}

func (b *Bouncer) oldDraft(buffer domain.BufferID, kind domain.BufferKind, line ircconn.Line, ownNick string) history.Draft {
	relayed := relays.Line{}
	if !line.Self && line.Kind == domain.KindMessage {
		relayed, _ = b.relays[relayKey{buffer: buffer, nick: domain.Fold(line.Nick)}].shape.Read(line.Text)
	}
	heard := line.Said()
	if relayed.Cut > 0 {
		heard = line.Text[relayed.Cut:]
	}
	addressed := kind == domain.BufferQuery && line.Kind != domain.KindNotice
	return history.Draft{
		Buffer:    buffer,
		Time:      domain.UnixMilli(line.Time.UnixMilli()),
		Kind:      line.Kind,
		Nick:      line.Nick,
		Text:      line.Text,
		Style:     line.Style,
		Role:      line.Role,
		Self:      line.Self,
		MsgID:     line.MsgID,
		Highlight: !line.Self && (addressed || b.pings(heard, ownNick)) && !sameNick(relayed.Speaker, ownNick),
		Speaker:   relayed.Speaker,
		Cut:       relayed.Cut,
		Origin:    domain.Origin{User: line.User, Account: line.Account, Command: line.Command, ReplyTo: line.ReplyTo},

		AudienceUnknown: line.AudienceUnknown,
	}
}
