package bouncer

import (
	"context"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (s networkSink) Topic(target string, topic domain.Topic) {
	s.enqueue(func(ctx context.Context, running *network) {
		if running.leaving[domain.Fold(target)].deleted {
			return
		}
		if err := s.bouncer.setTopic(ctx, running, target, topic); err != nil {
			s.bouncer.log.Error().Err(err).Str("target", target).Msg("could not keep a topic or a message of the day")
		}
	})
}

func (b *Bouncer) setTopic(ctx context.Context, running *network, target string, topic domain.Topic) error {
	if target != "" && !domain.IsChannelName(target) {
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
