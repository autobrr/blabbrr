package bouncer

import (
	"context"
	"encoding/json/v2"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// holdDirect lets the messages of the direct connection wait in the database
// until showDirect, because the last ones from soju are older.
func (w *sojuMove) holdDirect(ctx context.Context) error {
	_, err := w.bouncer.moveStep(ctx, func(context.Context) (struct{}, error) {
		running, err := w.bouncer.running(w.network)
		if err == nil {
			running.directWaits = true
		}
		return struct{}{}, err
	})
	return err
}

// receive saves a message from the direct connection before the next one is
// read. It stays here, even if the network goes back to soju.
func (w *sojuMove) receive(ctx context.Context, line ircconn.Line) {
	_, err := finish(context.WithoutCancel(ctx), w.bouncer, func(ctx context.Context) (struct{}, error) {
		running, err := w.bouncer.running(w.network)
		if err != nil {
			return struct{}{}, err
		}
		if running.directWaits && !running.forgets(&line) {
			err := w.keep(ctx, line)
			if err == nil {
				line.Settle(true)
				if w.bouncer.options.Autobrr {
					running.live.prepare(&line).finish(nil)
				}
				return struct{}{}, nil
			}
			w.log.Error().Err(err).Msg("could not let a message from the direct connection wait for the last ones from soju")
		}
		w.bouncer.intake.receive(operation{network: w.network, generation: running.generation, line: &line, direct: w.plan.Config.Nick, released: true})
		w.bouncer.intake.flush()
		return struct{}{}, nil
	})
	if err != nil {
		w.log.Error().Err(err).Msg("could not take in a message from the direct connection")
	}
}

func (w *sojuMove) keep(ctx context.Context, line ircconn.Line) error {
	encoded, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("encode a message from the direct connection: %w", err)
	}
	return w.bouncer.store.KeepWaitingLine(ctx, w.network, history.WaitingLine{Nick: w.plan.Config.Nick, Line: string(encoded)})
}

// showDirect puts the waiting messages in their conversations. A stop or an
// error leaves each of them either there or waiting, so it can run again. It
// ends at the first one that cannot be saved, so they keep their order.
func (w *sojuMove) showDirect(ctx context.Context) error {
	for shown := false; !shown; {
		var err error
		if shown, err = w.bouncer.moveStep(ctx, w.showSome); err != nil {
			return err
		}
	}
	return nil
}

func (w *sojuMove) showSome(ctx context.Context) (all bool, err error) {
	b := w.bouncer
	running, err := b.running(w.network)
	if err != nil {
		return false, err
	}
	waiting, err := b.reader.WaitingLines(ctx, w.network, burstLimit)
	if err != nil {
		return false, err
	}
	if len(waiting) == 0 {
		running.directWaits = false
		return true, nil
	}
	b.intake.flush()
	for _, each := range waiting {
		var line ircconn.Line
		if err := json.Unmarshal([]byte(each.Line), &line); err != nil {
			return false, fmt.Errorf("decode a message from the direct connection: %w", err)
		}
		saved := false
		line.Settled = func(kept bool) { saved = kept }
		b.intake.receive(operation{network: w.network, generation: running.generation, line: &line, direct: each.Nick, waiting: each.ID, released: true})
		b.intake.flush()
		if !saved {
			return false, errUnsaved
		}
		if err := b.store.DropWaitingLine(ctx, each.ID); err != nil {
			return false, err
		}
	}
	return false, nil
}

// settleDirect shows what still waits when a move goes back. soju has the
// network off at first, so what it stored last is older than all of it.
func (w *sojuMove) settleDirect(ctx context.Context) error {
	waiting, err := w.bouncer.reader.WaitingLines(ctx, w.network, 1)
	if err != nil {
		return err
	}
	if len(waiting) > 0 {
		if err := w.lookAgain(ctx, loginPatience); err != nil {
			w.log.Debug().Err(err).Msg("messages from the direct connection show before the last ones from soju")
		}
	}
	return w.showDirect(ctx)
}
