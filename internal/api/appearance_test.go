package api

import (
	"encoding/json/v2"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestAnAppearanceIsSharedOnlyByTheUserItBelongsTo(t *testing.T) {
	users := startTwoUsers(t)
	const path = "api/preferences"
	body := func(user, theme string) string {
		return `{"shareAppearance":{"userId":"` + user + `","choices":{"theme":"` + theme + `","mode":"system","variations":{"nord":"frost"}}}}`
	}
	appearance := func(reply string) *domain.Appearance {
		t.Helper()
		var saved domain.Preferences
		if err := json.Unmarshal([]byte(reply), &saved); err != nil {
			t.Fatal(err)
		}
		return saved.Appearance
	}
	read := func(who browser) *domain.Appearance {
		t.Helper()
		return appearance(who.expect("reading the preferences", http.MethodGet, path, "", http.StatusOK))
	}

	newBrowser(t, users.server, "/").expect("a stranger shares", http.MethodPatch, path, body(users.adaID, "nord"), http.StatusUnauthorized)
	for _, user := range []string{users.brynID, "", "gone"} {
		refused := users.ada.expect("sharing for "+user, http.MethodPatch, path, strings.Replace(body(user, "nord"), "{", `{"emoticons":false,`, 1), http.StatusForbidden)
		if strings.Contains(refused, users.adaID) || strings.Contains(refused, users.brynID) {
			t.Errorf("the refusal names a user: %s", refused)
		}
	}
	if got := read(users.ada); got != nil {
		t.Fatalf("a refused share saved %+v", got)
	}
	if reply := users.ada.expect("reading the preferences", http.MethodGet, path, "", http.StatusOK); !strings.Contains(reply, `"emoticons":true`) {
		t.Errorf("a refused share saved the rest of the change: %s", reply)
	}

	want := &domain.Appearance{Theme: "nord", Mode: "system", Variations: map[string]string{"nord": "frost"}}
	reply := users.ada.expect("ada shares", http.MethodPatch, path, body(users.adaID, "nord"), http.StatusOK)
	if got := appearance(reply); !reflect.DeepEqual(got, want) {
		t.Fatalf("sharing answered %+v, want %+v", got, want)
	}
	if strings.Contains(reply, users.adaID) {
		t.Errorf("the preferences name their user: %s", reply)
	}
	late := users.ada.expect("another device of ada shares", http.MethodPatch, path, body(users.adaID, "dracula"), http.StatusConflict)
	if !strings.Contains(late, "already share") || strings.Contains(late, "bouncer") {
		t.Errorf("the conflict says %s", late)
	}
	users.ada.expect("ada shares something impossible", http.MethodPatch, path, body(users.adaID, strings.Repeat("a", 101)), http.StatusConflict)
	users.ada.expect("an older client changes a setting", http.MethodPatch, path, `{"emoticons":false}`, http.StatusOK)
	if got := read(users.ada); !reflect.DeepEqual(got, want) {
		t.Errorf("ada has %+v, want %+v", got, want)
	}
	if got := read(users.bryn); got != nil {
		t.Errorf("bryn has the appearance %+v of another user", got)
	}
	users.bryn.expect("bryn shares something impossible", http.MethodPatch, path, body(users.brynID, strings.Repeat("a", 101)), http.StatusBadRequest)
}

func TestASharedAppearanceReachesOpenAndNewStreams(t *testing.T) {
	users := startTwoUsers(t)
	open := func() stream {
		t.Helper()
		return streamWith(t, &http.Client{Jar: users.ada.client.Jar}, users.server.URL+"/api/events")
	}
	watching := open()
	if snapshot := watching.next(t, "snapshot"); strings.Contains(snapshot.data, `"appearance"`) {
		t.Fatalf("an unshared appearance is in the snapshot: %s", snapshot.data)
	}
	users.ada.expect("ada shares", http.MethodPatch, "api/preferences", `{"shareAppearance":{"userId":"`+users.adaID+`","choices":{}}}`, http.StatusOK)
	if shared := watching.next(t, "preferences"); !strings.Contains(shared.data, `"appearance":{}`) {
		t.Errorf("open streams heard %s", shared.data)
	}
	if snapshot := open().next(t, "snapshot"); !strings.Contains(snapshot.data, `"appearance":{}`) {
		t.Errorf("the next snapshot is %s", snapshot.data)
	}
}
