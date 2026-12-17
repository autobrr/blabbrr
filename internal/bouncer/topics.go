package bouncer

import (
	"context"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/fish"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

func (s networkSink) Topic(target string, topic domain.Topic) {
	s.enqueue(func(ctx context.Context, running *network) {
		if fish.Sealed(topic.Text) {
			topic = s.bouncer.reread(running, target, topic)
		}
		if err := s.bouncer.setTopic(ctx, running, target, topic); err != nil {
			s.bouncer.log.Error().Err(err).Str("target", target).Msg("could not keep a topic or a message of the day")
		}
	})
}

func (b *Bouncer) reread(running *network, target string, topic domain.Topic) domain.Topic {
	b.mu.RLock()
	session := running.session
	b.mu.RUnlock()
	if session == nil {
		return topic
	}
	if opened, readable := session.Unsealed(target, topic.Text); readable {
		topic.Text, topic.Style = ircconn.Styled(opened)
	}
	return topic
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
