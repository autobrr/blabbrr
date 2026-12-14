package bouncer

import (
	"context"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (s networkSink) Topic(target string, topic domain.Topic) {
	err := s.bouncer.enqueue(s.ctx, func(ctx context.Context) {
		if err := s.bouncer.setTopic(ctx, s.id, target, topic); err != nil {
			s.bouncer.log.Error().Err(err).Str("target", target).Msg("could not keep a topic or a message of the day")
		}
	})
	if err != nil {
		s.bouncer.log.Debug().Err(err).Msg("dropped a topic after shutdown")
	}
}

func (b *Bouncer) setTopic(ctx context.Context, id domain.NetworkID, target string, topic domain.Topic) error {
	if target != "" && !domain.IsChannelName(target) {
		return nil
	}
	b.mu.RLock()
	running, known := b.networks[id]
	b.mu.RUnlock()
	if !known {
		return nil
	}
	buffer, _, _, err := b.bufferFor(ctx, running, target, nil)
	if err != nil {
		return err
	}
	changed, moved, err := b.store.SetTopic(ctx, buffer, topic)
	if err != nil || !moved {
		return err
	}
	b.hub.Publish(domain.BufferChanged{Buffer: changed})
	return nil
}
