package api

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/tmaxmax/go-sse"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/push"
)

var wire = jsontext.AllowInvalidUTF8(true)

const (
	heartbeatInterval = 15 * time.Second
	eventWriteTimeout = 10 * time.Second
	alertLineWait     = time.Second
	replayLimit       = 2000
)

type sessionOutput struct {
	request  *http.Request
	accounts *auth.Accounts
	dst      http.ResponseWriter
}

func (o sessionOutput) Write(p []byte) (int, error) {
	ctx := o.request.Context()
	if _, err := o.accounts.CheckSession(ctx, sessionOf(ctx).SessionID); err != nil {
		return 0, err
	}
	return o.dst.Write(p)
}

type streamResponse struct {
	http.ResponseWriter
	pending *bufio.Writer
}

func (w streamResponse) Write(p []byte) (int, error) {
	return w.pending.Write(p)
}

func (w streamResponse) FlushError() error {
	if err := w.pending.Flush(); err != nil {
		return err
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

type eventWriter struct {
	session    *sse.Session
	controller *http.ResponseController
	lastSent   domain.MessageID
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	// Check access per write to the client, including during long replays.
	output := sessionOutput{r, s.accounts, w}
	session, err := sse.Upgrade(streamResponse{w, bufio.NewWriterSize(output, 16<<10)}, r)
	if err != nil {
		respondError(w, http.StatusBadRequest, "this connection cannot stream events")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	writer := &eventWriter{session: session, controller: http.NewResponseController(w)}

	var notifications <-chan push.Note
	if r.URL.Query().Get("notifications") == "1" {
		var unsubscribe func()
		notifications, unsubscribe = s.notifier.Listen()
		defer unsubscribe()
	}
	resumeFrom, resuming := resumePoint(session, r)
	snapshot, subscription, err := s.chat.Watch(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	defer subscription.Close()
	defer s.chat.Attach()()
	connection, disconnect := s.notifier.Connect(sessionOf(r.Context()).SessionID)
	defer disconnect()

	initial := struct {
		bouncer.Snapshot
		Features   []string         `json:"features"`
		Uploads    *destinationList `json:"uploads,omitzero"`
		Connection string           `json:"connection"`
	}{Snapshot: snapshot, Features: s.compat.Features, Connection: connection}
	var changes <-chan domain.Event
	var lagged <-chan struct{}
	if s.destinations != nil {
		list, sub, err := s.destinations.Connect(r.Context(), sessionOf(r.Context()).SessionID)
		if err != nil {
			return
		}
		defer sub.Close()
		changes, lagged = sub.Events(), sub.Lagged()
		initial.Uploads = new(s.collection(list))
	}
	if writer.write("snapshot", eventID(snapshot.Head), initial) != nil {
		return
	}
	if resuming && resumeFrom != snapshot.Head {
		missed, complete, err := s.history.Since(r.Context(), resumeFrom, replayLimit)
		switch {
		case err != nil:
			s.log.Error().Err(err).Msg("event replay failed")
			return
		case !complete || resumeFrom > snapshot.Head:
			if writer.write("reset", eventID(snapshot.Head), map[string]domain.MessageID{"head": snapshot.Head}) != nil {
				return
			}
		default:
			for _, message := range missed {
				if writer.message(message) != nil {
					return
				}
			}
		}
	}
	writer.lastSent = max(writer.lastSent, snapshot.Head)
	if writer.flush() != nil {
		return
	}

	events := subscription.Events()
	heartbeat := time.NewTicker(s.heartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.stopping:
			return
		case <-lagged:
			return
		case <-changes:
			list, err := s.destinations.List(r.Context(), sessionOf(r.Context()).SessionID)
			if err != nil || writer.write("upload-destinations", "", s.collection(list)) != nil || writer.flush() != nil {
				return
			}
		case <-subscription.Lagged():
			return
		case <-heartbeat.C:
			if writer.heartbeat() != nil {
				return
			}
		case note := <-notifications:
			if writer.alert(r.Context(), note, events) != nil {
				return
			}
		case event := <-events:
			if writer.event(event) != nil {
				return
			}
			// This stream is the only reader. Include the rest of the queued burst without waiting.
			for range len(events) {
				if writer.event(<-events) != nil {
					return
				}
			}
			if writer.flush() != nil {
				return
			}
		}
	}
}

func resumePoint(session *sse.Session, r *http.Request) (domain.MessageID, bool) {
	if header := session.LastEventID.String(); header != "" {
		return queryID[domain.MessageID](header), true
	}
	if r.URL.Query().Has("after") {
		return queryID[domain.MessageID](r.URL.Query().Get("after")), true
	}
	return 0, false
}

func eventID(id domain.MessageID) string {
	return strconv.FormatInt(int64(id), 10)
}

func (w *eventWriter) event(event domain.Event) error {
	switch event := event.(type) {
	case domain.MessageAppended:
		if event.Message.ID <= w.lastSent {
			return nil
		}
		return w.message(event.Message)
	case domain.BufferChanged:
		if event.Order != nil {
			if err := w.event(*event.Order); err != nil {
				return err
			}
		}
		return w.write("buffer", "", event.Buffer)
	case domain.ReadChanged:
		return w.write("read", "", event.State)
	case domain.NetworkChanged:
		return w.write("network", "", event.Status)
	case domain.MembersChanged:
		return w.write("members", "", event)
	case domain.MessagesRevised:
		return w.write("revised", "", struct {
			Buffer   domain.BufferID  `json:"buffer"`
			Messages []domain.Message `json:"messages"`
		}{event.Buffer, event.Messages})
	case domain.PreferencesChanged:
		return w.write("preferences", "", event.Preferences)
	case domain.BuffersOrdered:
		return w.write("buffers-ordered", "", event)
	case domain.ConversationsOrdered:
		return w.write("conversations-ordered", "", event)
	case domain.NetworksOrdered:
		return w.write("networks-ordered", "", struct {
			Networks []domain.NetworkID `json:"networks"`
		}{event.Networks})
	case domain.SojuJobChanged:
		return w.write("soju-job", "", event.Job)
	case domain.SojuMoveChanged:
		return w.write("soju-move", "", event.Move)
	case domain.NetworkRemoved:
		return w.write("network-removed", "", struct {
			ID domain.NetworkID `json:"id"`
		}{event.ID})
	case domain.BufferRemoved:
		return w.write("buffer-removed", "", struct {
			ID      domain.BufferID  `json:"id"`
			Network domain.NetworkID `json:"network"`
		}{event.ID, event.Network})
	}
	return nil
}

func (w *eventWriter) alert(ctx context.Context, note push.Note, events <-chan domain.Event) error {
	for range len(events) {
		if err := w.event(<-events); err != nil {
			return err
		}
	}
	deadline := time.NewTimer(alertLineWait)
	defer deadline.Stop()
	for w.lastSent < note.Message {
		select {
		case event := <-events:
			if err := w.event(event); err != nil {
				return err
			}
		case <-deadline.C:
			return w.notify(note)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return w.notify(note)
}

func (w *eventWriter) notify(note push.Note) error {
	if err := w.write("notification", "", note); err != nil {
		return err
	}
	return w.flush()
}

func (w *eventWriter) message(message domain.Message) error {
	w.lastSent = message.ID
	return w.write("message", eventID(message.ID), message)
}

func (w *eventWriter) write(kind, id string, payload any) error {
	body, err := json.Marshal(payload, wire)
	if err != nil {
		return err
	}
	message := &sse.Message{Type: sse.Type(kind)}
	if id != "" {
		message.ID = sse.ID(id)
	}
	message.AppendData(string(body))
	_ = w.controller.SetWriteDeadline(time.Now().Add(eventWriteTimeout))
	return w.session.Send(message)
}

func (w *eventWriter) heartbeat() error {
	if err := w.write("ping", "", map[string]int64{"at": time.Now().UnixMilli()}); err != nil {
		return err
	}
	return w.flush()
}

func (w *eventWriter) flush() error {
	_ = w.controller.SetWriteDeadline(time.Now().Add(eventWriteTimeout))
	return w.session.Flush()
}
