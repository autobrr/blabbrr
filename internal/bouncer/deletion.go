package bouncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// DeletionSize counts the messages that deleting a conversation removes.
func (b *Bouncer) DeletionSize(ctx context.Context, id domain.BufferID) (int64, error) {
	return b.reader.DeletionSize(ctx, id)
}

// DeleteConversation leaves an open channel or closes an open private chat,
// then deletes the conversation and its history for good. Every device drops
// the conversation at once. Maintain removes the history in the background.
func (b *Bouncer) DeleteConversation(ctx context.Context, id domain.BufferID) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		room, err := b.reader.BufferMeta(ctx, id)
		if err != nil {
			return struct{}{}, err
		}
		running, err := b.running(room.Network)
		if err != nil {
			return struct{}{}, err
		}
		switch room.Kind {
		case domain.BufferChannel:
			granted, err := b.reader.AutobrrChannels(ctx, room.Network)
			if err != nil {
				return struct{}{}, err
			}
			folded := domain.Fold(room.Name)
			if slices.ContainsFunc(granted, func(name string) bool { return domain.Fold(name) == folded }) {
				return struct{}{}, readByAutobrr(room.Name)
			}
			if _, err := running.catchUp.saveSent(room.Name); err != nil {
				return struct{}{}, err
			}
			saved := slices.ContainsFunc(b.configOf(running).Channels, sameChannel(room.Name))
			if !room.Closed || saved {
				err := b.part(ctx, running, []string{room.Name}, "", "")
				if _, revoked := errors.AsType[*history.AutobrrRevocationError](err); revoked {
					return struct{}{}, readByAutobrr(room.Name)
				}
				if err != nil {
					return struct{}{}, err
				}
			}
		case domain.BufferQuery:
			sent, err := running.catchUp.saveSent(room.Name)
			if err != nil {
				return struct{}{}, err
			}
			if sent || !room.Closed {
				if err := b.close(ctx, running, room); err != nil {
					return struct{}{}, err
				}
			}
		case domain.BufferServer:
			return struct{}{}, fmt.Errorf("%w: %w", ErrInvalid, history.ErrDeleteKind)
		}
		saved := b.place(ctx, nil)
		gone, err := b.store.BeginDeletion(ctx, id, running.catchUp.looksAt(), running.catchUp.arrived(room.Name))
		if errors.Is(err, history.ErrDeleteOpen) || errors.Is(err, history.ErrDeleteKind) {
			return struct{}{}, fmt.Errorf("%w: %w", ErrRefused, err)
		}
		if err != nil {
			return struct{}{}, err
		}
		for name, cached := range running.buffers {
			if cached == id {
				delete(running.buffers, name)
			}
		}
		if left, waiting := running.leaving[domain.Fold(room.Name)]; waiting && room.Kind == domain.BufferChannel {
			left.deleted, left.rejoined = true, false
			running.leaving[domain.Fold(room.Name)] = left
		}
		b.publishRemoval(gone.Network, saved, id)
		running.catchUp.forget(room.Name, gone.Soju)
		select {
		case b.maintenanceWake <- struct{}{}:
		default:
		}
		return struct{}{}, nil
	})
	return err
}

func readByAutobrr(channel string) error {
	return fmt.Errorf("%w: autobrr reads %s. Run blabbrr autobrr revoke first, or grant the network again without this channel", ErrRefused, channel)
}

// departure counts the PARTs to a channel that the network has not answered yet.
type departure struct {
	parts    int
	deleted  bool
	rejoined bool
}

// forgets reports whether a line belongs to a channel that blabbrr left to
// delete it and that the network has not yet confirmed leaving. The echo of
// our PART, or the error that answers it, ends the wait and is dropped too.
// The answer to a JOIN sent before the PART is late as well, unless you asked
// to join again.
func (n *network) forgets(line *ircconn.Line) bool {
	if len(n.leaving) == 0 {
		return false
	}
	if line.NotIn != "" {
		n.parted(domain.Fold(line.NotIn))
		return false
	}
	folded := domain.Fold(line.Target)
	left, waiting := n.leaving[folded]
	if !waiting {
		return false
	}
	switch {
	case left.rejoined && line.Self && line.Kind == domain.KindJoin:
		delete(n.leaving, folded)
		return false
	case line.Self && line.Kind == domain.KindPart, line.Kind == domain.KindError && !line.JoinRefused:
		if left.deleted && line.Kind == domain.KindPart {
			n.catchUp.gone(line.Target, domain.UnixMilli(line.Time.UnixMilli()))
		}
		n.parted(folded)
	}
	return left.deleted
}

// parted notes that the network answered one PART to a channel.
func (n *network) parted(folded string) {
	left, waiting := n.leaving[folded]
	if !waiting {
		return
	}
	if left.parts--; left.parts > 0 {
		n.leaving[folded] = left
	} else {
		delete(n.leaving, folded)
	}
}

// removeDeleted removes the history of deleted conversations in small
// batches and yields to chat between them.
func (b *Bouncer) removeDeleted(ctx context.Context) error {
	pause := time.NewTimer(0)
	defer pause.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-pause.C:
		}
		if len(b.ops) > 0 || b.store.CheckpointBehind() {
			pause.Reset(10 * expiryBudget)
			continue
		}
		type step struct {
			took time.Duration
			more bool
		}
		done, err := perform(ctx, b, func(ctx context.Context) (step, error) {
			start := time.Now()
			more, err := b.store.DeleteStep(ctx)
			return step{took: time.Since(start), more: more}, err
		})
		if err != nil || !done.more {
			return err
		}
		pause.Reset(max(expiryBudget, 4*done.took))
	}
}
