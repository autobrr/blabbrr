package api

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAReplyToAnUnknownAudienceIsRefused(t *testing.T) {
	started := startRig(t, Config{})
	long := time.Now().Add(-90 * 24 * time.Hour).Truncate(time.Second)
	soju, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{
		Accounts: map[string]string{"silt": "hunter2"},
		Upstreams: []simnet.Upstream{{Name: "sim", Nick: "silt", State: "connected", Archive: &simnet.Archive{TextLogs: true, Chats: map[string][]simnet.Archived{
			"#lounge": {{At: long, Nick: "zeph", Text: "erased"}},
			"oak":     {{At: long, Nick: "oak", Text: "private"}},
		}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	heard := make(chan simnet.Heard, 8)
	soju.OnHeard(func(line simnet.Heard) {
		select {
		case heard <- line:
		case <-t.Context().Done():
		}
	})
	login := bouncer.SojuLogin{Address: soju.Addr(), Username: "silt", Password: "hunter2"}
	imported, err := started.chat.ImportSoju(t.Context(), login, []string{"sim"}, true)
	if err != nil {
		t.Fatal(err)
	}
	oldest := func(name string) domain.Message {
		t.Helper()
		for expired := time.After(waitLimit); ; {
			if buffer, err := started.reader.BufferNamed(t.Context(), imported[0].ID, name); err == nil {
				page, err := started.reader.Page(t.Context(), buffer.ID, history.Latest(), 50)
				if err != nil {
					t.Fatal(err)
				}
				for _, message := range page.Messages {
					if message.Kind == domain.KindMessage {
						return message
					}
				}
			}
			select {
			case <-time.After(5 * time.Millisecond):
			case <-expired:
				t.Fatalf("%s never got its old message", name)
			}
		}
	}
	erased, private := oldest("#lounge"), oldest("oak")
	ask := func(method, path, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		started.handler.ServeHTTP(response, request)
		return response
	}
	refuses := func(what string, response *httptest.ResponseRecorder) {
		t.Helper()
		var answer struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil || response.Code != http.StatusBadRequest ||
			answer.Error != "You can’t reply because soju didn’t save who could read this message. You can still write a new message." {
			t.Errorf("%s answered %d %q, %v", what, response.Code, answer.Error, err)
		}
	}
	room := fmt.Sprintf("/api/buffers/%d/messages", erased.Buffer)
	refuses("a reply from an older client", ask(http.MethodPost, room, fmt.Sprintf(`{"text":"no","clientTag":"a","replyTo":%d}`, erased.ID)))
	for _, quote := range []string{"", "auto", "always", "never"} {
		refuses("the plan", ask(http.MethodGet, fmt.Sprintf("/api/messages/%d/reply-plan?quote=%s", erased.ID, quote), ""))
		refuses("the reply", ask(http.MethodPost, room, fmt.Sprintf(`{"text":"no","clientTag":"b","replyTo":%d,"quote":%q}`, erased.ID, quote)))
	}
	if response := ask(http.MethodGet, fmt.Sprintf("/api/messages/%d/reply-plan?quote=never", private.ID), ""); response.Code != http.StatusOK {
		t.Errorf("the plan for a private message answered %d %s", response.Code, response.Body)
	}
	for _, message := range []domain.Message{erased, private} {
		listed := ask(http.MethodGet, fmt.Sprintf("/api/buffers/%d/messages?around=%d", message.Buffer, message.ID), "").Body.String()
		if strings.Contains(listed, `"audienceUnknown":true`) != (message.ID == erased.ID) || strings.Contains(listed, `"audienceUnknown":false`) {
			t.Errorf("the messages read %s", listed)
		}
	}
	select {
	case got := <-heard:
		t.Errorf("the network heard %+v", got)
	default:
	}
}
