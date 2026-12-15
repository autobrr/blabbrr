package domain

import (
	"fmt"
	"slices"
	"strings"
)

type Events uint8

var activity = [...]MessageKind{KindJoin, KindPart, KindQuit, KindNick, KindMode, KindTopic, KindKick}

const AllEvents Events = 1<<len(activity) - 1

func EventBit(kind MessageKind) Events {
	if index := slices.Index(activity[:], kind); index >= 0 {
		return 1 << index
	}
	return 0
}

func (events Events) Includes(kind MessageKind) bool {
	return events != 0 && events&EventBit(kind) != 0
}

func ParseEvents(values []string) (Events, error) {
	var selected Events
	for _, list := range values {
		for raw := range strings.SplitSeq(list, ",") {
			name := strings.ToLower(strings.TrimSpace(raw))
			if name == "activity" {
				selected = AllEvents
				continue
			}
			bit := EventBit(MessageKind(name))
			if bit == 0 {
				return 0, fmt.Errorf("unknown event %q. Choose join, part, quit, nick, mode, topic, kick or activity", raw)
			}
			selected |= bit
		}
	}
	return selected, nil
}
