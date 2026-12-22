package push_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"testing"
	"testing/synctest"

	"github.com/s0up4200/blabbrr/internal/push"
)

func TestContractPushAlert(t *testing.T) {
	alerts := make(map[string]map[string]string)
	started := start(t, push.Options{}, nil)
	browser := newPhone(t)
	if err := started.notifier.Register(t.Context(), browser.device(started.service.URL+"/browser")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(41, 1, "zeph", "silt: hello"))
	alerts["browser"] = alertFields(t, browser.open(t, started.next(t).body))
	synctest.Test(t, func(t *testing.T) {
		r := relay(t, 201)
		defer r.stop()
		owner := newPhone(t)
		r.mentions.Store(3)
		r.send(t, owner, "zeph", "silt: hello")
		if len(r.requests) != 1 {
			t.Fatalf("the relay got %d alerts, want 1", len(r.requests))
		}
		alerts["phone"] = alertFields(t, owner.open(t, r.requests[0].body))
	})
	for device, fields := range alerts {
		for _, want := range []string{"title", "body", "buffer", "message", "session"} {
			if fields[want] == "" {
				t.Errorf("the alert for the %s lacks %s", device, want)
			}
		}
	}
	directory := os.Getenv("BLABBRR__CONTRACT")
	if directory == "" {
		return
	}
	contract, err := json.Marshal(alerts, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("push.json", contract, 0o600); err != nil {
		t.Fatal(err)
	}
}

func alertFields(t *testing.T, alert []byte) map[string]string {
	t.Helper()
	var values map[string]jsontext.Value
	if err := json.Unmarshal(alert, &values); err != nil {
		t.Fatal(err)
	}
	fields := make(map[string]string, len(values))
	for name, value := range values {
		kind := value.Kind()
		if kind == jsontext.KindTrue || kind == jsontext.KindFalse {
			fields[name] = "boolean"
			continue
		}
		fields[name] = kind.String()
	}
	return fields
}
