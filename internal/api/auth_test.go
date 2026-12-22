package api

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
)

func TestALoginFromBeforeSeveralUsersIsBoundToItsUser(t *testing.T) {
	var codec scs.GobCodec
	deadline := time.Now().Add(time.Hour).Truncate(time.Second)
	saved, err := codec.Encode(deadline, map[string]any{passKey: "stamp", "theme": "nord"})
	if err != nil {
		t.Fatal(err)
	}
	rebound, stamp, err := RebindLogin(saved, "0123456789abcdef")
	if err != nil || stamp != "stamp" {
		t.Fatalf("rebinding gave stamp %q %v, want the saved stamp", stamp, err)
	}
	gotDeadline, values, err := codec.Decode(rebound)
	if err != nil {
		t.Fatal(err)
	}
	if !gotDeadline.Equal(deadline) || values[userKey] != "0123456789abcdef" || values[passKey] != "stamp" || values["theme"] != "nord" {
		t.Fatalf("the rebound login holds %v until %v, want the user added and everything else kept", values, gotDeadline)
	}
	if _, _, err := RebindLogin([]byte("not a login"), "0123456789abcdef"); err == nil {
		t.Fatal("rebinding data that is not a login went through")
	}
}

func TestABusyServerAnswersASignInLikeTooManyFailedAttempts(t *testing.T) {
	for err, want := range map[error]string{
		auth.ErrThrottled: "too many failed attempts, try again in a minute",
		auth.ErrBusy:      "server busy, try again in a few seconds",
	} {
		answer := httptest.NewRecorder()
		(&Server{site: &site{log: zerolog.Nop()}}).fail(answer, err)
		var body struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(answer.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if answer.Code != http.StatusTooManyRequests || body.Error != want {
			t.Errorf("%v gave %d %q, want 429 %q", err, answer.Code, body.Error, want)
		}
	}
}
