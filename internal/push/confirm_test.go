package push_test

import (
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestARelayConfirmationFollowsAStartARegistrationAndAPasswordChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stored := newPhone(t).device(relayAddress)
		legacy := newPhone(t).device(relayAddress + "/legacy")
		legacy.SessionID = ""
		r := &relayRun{}
		r.start(t, nil, stored, newPhone(t).device("https://browser.invalid/send"), legacy)
		defer r.stop()
		once := func(when, address string) {
			t.Helper()
			seen := r.confirmations()
			if len(seen) != 1 || seen[0].path != address || len(seen[0].body) != 0 {
				t.Fatalf("%s sent %+v, want one empty confirmation to %s", when, seen, address)
			}
			header := seen[0].header
			signed := header.Get("Authorization")
			if !strings.HasPrefix(signed, "vapid t=") || !strings.HasSuffix(signed, "k="+r.notifier.PublicKey()) {
				t.Fatalf("%s sent %q, want the account's signature", when, signed)
			}
			if agent := header.Get("User-Agent"); len(header) != 2 || !strings.HasSuffix(agent, "("+runtime.GOOS+" "+runtime.GOARCH+")") {
				t.Fatalf("%s sent the headers %v, want only the signature and the version", when, header)
			}
		}
		once("a start", relayAddress)
		added := newPhone(t).device(relayAddress + "/added")
		added.SessionID = "other"
		if err := r.notifier.Register(t.Context(), added); err != nil {
			t.Fatal(err)
		}
		once("a registration", added.Endpoint)
		if err := r.notifier.Register(t.Context(), newPhone(t).device("https://browser.invalid/other")); err != nil {
			t.Fatal(err)
		}
		if err := r.DropSessionPushDevices(t.Context(), added.SessionID); err != nil {
			t.Fatal(err)
		}
		r.notifier.RenewSession(t.Context(), "signed in", "renewed")
		once("a password change", relayAddress)
		advance(t, 48*time.Hour)
		if seen := r.confirmations(); len(seen) != 0 {
			t.Fatalf("a confirmed phone was confirmed again: %+v", seen)
		}
	})
}

func TestARelayConfirmationIsRetriedUntilItGetsThrough(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &relayRun{answers: []int{0, 503, 404, 405, 429, 403, 204}}
		r.start(t, nil, newPhone(t).device(relayAddress))
		defer r.stop()
		began := time.Now()
		advance(t, 48*time.Hour)
		var after []time.Duration
		for _, seen := range r.confirmations() {
			after = append(after, seen.at.Sub(began))
		}
		first := time.Minute + 10*time.Minute + time.Hour
		want := []time.Duration{0, time.Minute, 11 * time.Minute, first, first + 6*time.Hour, first + 12*time.Hour, first + 18*time.Hour}
		if !slices.Equal(after, want) {
			t.Fatalf("confirmed after %v, want %v", after, want)
		}
	})
}

func TestANewRegistrationTakesTheTurnOfAWaitingConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &relayRun{answers: []int{503, 503, 503, 503, 503}}
		device := newPhone(t).device(relayAddress)
		r.start(t, nil, device)
		defer r.stop()
		advance(t, 2*time.Hour)
		if seen := r.confirmations(); len(seen) != 4 {
			t.Fatalf("got %d attempts in two hours, want 4", len(seen))
		}
		again := time.Now()
		if err := r.notifier.Register(t.Context(), device); err != nil {
			t.Fatal(err)
		}
		advance(t, 24*time.Hour)
		seen := r.confirmations()
		if len(seen) != 2 || !seen[0].at.Equal(again) || !seen[1].at.Equal(again.Add(time.Minute)) {
			t.Fatalf("got %+v, want one attempt at once and one after a minute", seen)
		}
	})
}

func TestARegistrationDuringAConfirmationIsConfirmedAsWell(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		r := &relayRun{hold: hold}
		device := newPhone(t).device(relayAddress)
		r.start(t, nil, device)
		defer r.stop()
		if err := r.notifier.Register(t.Context(), device); err != nil {
			t.Fatal(err)
		}
		close(hold)
		if seen := r.confirmations(); len(seen) != 2 {
			t.Fatalf("got %d confirmations, want one for each registration", len(seen))
		}
	})
}

func TestNoAnswerToAConfirmationRemovesAPhone(t *testing.T) {
	for _, answer := range []int{0, 200, 400, 403, 404, 405, 410, 429, 500, 503, 504} {
		synctest.Test(t, func(t *testing.T) {
			r := &relayRun{answers: []int{answer}, results: []int{201}}
			if answer == http.StatusGatewayTimeout {
				r.hold = make(chan struct{})
			}
			owner := newPhone(t)
			r.start(t, nil, owner.device(relayAddress))
			defer r.stop()
			advance(t, 30*time.Second)
			if seen := r.confirmations(); len(seen) != 1 {
				t.Fatalf("%d: got %d attempts", answer, len(seen))
			}
			r.mention(t, 1, "zeph", "still there?")
			if len(r.requests) != 1 || owner.read(t, r.requests[0].body).Body != "still there?" {
				t.Fatalf("%d: the phone got no alert", answer)
			}
			advance(t, time.Minute)
			if seen := r.confirmations(); len(seen) != 1 {
				t.Fatalf("%d: got %d attempts after a minute, want 1", answer, len(seen))
			}
		})
	}
}

func TestAPhoneThatLeftGetsNoMoreConfirmations(t *testing.T) {
	for name, leave := range map[string]func(*testing.T, *relayRun){
		"removed": func(t *testing.T, r *relayRun) {
			if err := r.notifier.Forget(t.Context(), relayAddress, "signed in"); err != nil {
				t.Fatal(err)
			}
		},
		"signed out": func(_ *testing.T, r *relayRun) { r.signedOut.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &relayRun{answers: []int{503}}
				r.start(t, nil, newPhone(t).device(relayAddress))
				defer r.stop()
				r.confirmations()
				leave(t, r)
				advance(t, 48*time.Hour)
				if seen := r.confirmations(); len(seen) != 0 {
					t.Fatalf("got %d confirmations for a phone that left", len(seen))
				}
			})
		})
	}
}

func TestAConfirmationWaitsWhenTheSignInCannotBeChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &relayRun{}
		r.unsure.Store(true)
		r.start(t, nil, newPhone(t).device(relayAddress))
		defer r.stop()
		if seen := r.confirmations(); len(seen) != 0 {
			t.Fatalf("got %d confirmations without a checked sign-in", len(seen))
		}
		r.unsure.Store(false)
		advance(t, time.Minute)
		if seen := r.confirmations(); len(seen) != 1 {
			t.Fatalf("got %d confirmations after the check works again, want 1", len(seen))
		}
	})
}

func TestPhonesThatCannotBeReadAreConfirmedLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &relayRun{}
		r.unlisted.Store(true)
		r.start(t, nil, newPhone(t).device(relayAddress))
		defer r.stop()
		for _, after := range []string{"a start", "a password change"} {
			r.confirmations()
			r.unlisted.Store(false)
			advance(t, time.Minute-time.Second)
			if seen := r.confirmations(); len(seen) != 0 {
				t.Fatalf("%s sent %d confirmations before the minute was over", after, len(seen))
			}
			advance(t, time.Second)
			if seen := r.confirmations(); len(seen) != 1 {
				t.Fatalf("%s sent %d confirmations once the phones could be read, want 1", after, len(seen))
			}
			r.unlisted.Store(true)
			r.notifier.RenewSession(t.Context(), "signed in", "renewed")
		}
	})
}

func TestAPhoneThatWaitsForATurnIsConfirmedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turns := make(chan struct{}, 1)
		hold := make(chan struct{})
		r := &relayRun{}
		r.start(t, turns)
		defer r.stop()
		busy := &relayRun{hold: hold}
		busy.start(t, turns, newPhone(t).device(relayAddress))
		defer busy.stop()
		device := newPhone(t).device(relayAddress)
		for range 2 {
			if err := r.notifier.Register(t.Context(), device); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		r.notifier.RenewSession(t.Context(), "signed in", "renewed")
		if seen := r.confirmations(); len(seen) != 0 {
			t.Fatalf("got %d confirmations before its turn", len(seen))
		}
		close(hold)
		if seen := r.confirmations(); len(seen) != 1 {
			t.Fatalf("got %d confirmations, want 1", len(seen))
		}
	})
}

func TestRegisteringInALoopDoesNotFillTheWaitingList(t *testing.T) {
	for _, registered := range []int{199, 200} {
		synctest.Test(t, func(t *testing.T) {
			hold := make(chan struct{})
			r := &relayRun{hold: hold}
			r.start(t, nil, newPhone(t).device(relayAddress))
			defer r.stop()
			registerPhones(t, r, registered)
			if seen := r.confirmations(); len(seen) != 1 {
				t.Fatalf("got %d confirmations at once, want 1", len(seen))
			}
			r.listings.Store(0)
			close(hold)
			if seen := r.confirmations(); len(seen) != 16 {
				t.Fatalf("got %d confirmations, want one for each of the 16 phones that are left", len(seen))
			}
			if got := r.listings.Load(); got > 17 {
				t.Fatalf("%d confirmations waited after %d registrations, want at most 17", got, registered)
			}
		})
	}
}

func TestANewPhoneLeavesTheRetriesOfTheOthersAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &relayRun{always: http.StatusMethodNotAllowed}
		r.start(t, nil)
		defer r.stop()
		began := time.Now()
		registerPhones(t, r, 16)
		advance(t, 2*time.Hour)
		r.confirmations()
		added := newPhone(t).device(relayAddress + "/added")
		if err := r.notifier.Register(t.Context(), added); err != nil {
			t.Fatal(err)
		}
		if seen := r.confirmations(); len(seen) != 1 || seen[0].path != added.Endpoint {
			t.Fatalf("got %d confirmations for one new phone: %+v", len(seen), seen)
		}
		advance(t, 6*time.Hour)
		due, others := began.Add(time.Hour+11*time.Minute+6*time.Hour), 0
		for _, seen := range r.confirmations() {
			if seen.path == added.Endpoint {
				continue
			}
			if others++; !seen.at.Equal(due) {
				t.Fatalf("%s was tried again at %v, want %v", seen.path, seen.at, due)
			}
		}
		if others != 15 {
			t.Fatalf("%d of the other phones were tried again, want 15", others)
		}
	})
}

func TestARegisteredBrowserConfirmsNoPhone(t *testing.T) {
	for _, unlisted := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			r := &relayRun{}
			r.unlisted.Store(unlisted)
			r.start(t, nil, newPhone(t).device(relayAddress))
			defer r.stop()
			r.confirmations()
			r.unlisted.Store(false)
			r.always = http.StatusMethodNotAllowed
			refuseAndRemovePhones(t, r, 16)
			r.unlistedAfterSave = true
			r.failing.Store(2)
			if err := r.notifier.Register(t.Context(), newPhone(t).device("https://browser.invalid/send")); err != nil {
				t.Fatal(err)
			}
			r.failing.Store(0)
			r.unlisted.Store(false)
			if seen := r.confirmations(); len(seen) != 0 {
				t.Fatalf("a browser led to %d confirmations", len(seen))
			}
			advance(t, time.Minute)
			want := 0
			if unlisted {
				want = 1
			}
			if seen := r.confirmations(); len(seen) != want {
				t.Fatalf("got %d confirmations after a minute, want %d", len(seen), want)
			}
		})
	}
}

func TestAPhoneSavedBeforeAFailedReadIsConfirmedLater(t *testing.T) {
	for name, address := range map[string]string{"new": relayAddress, "waiting for a retry": relayAddress + "/0"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &relayRun{always: http.StatusMethodNotAllowed}
				r.start(t, nil)
				defer r.stop()
				registerPhones(t, r, 16)
				advance(t, 2*time.Hour)
				r.confirmations()
				r.unlistedAfterSave = true
				if err := r.notifier.Register(t.Context(), newPhone(t).device(address)); err != nil {
					t.Fatal(err)
				}
				if seen := r.confirmations(); len(seen) != 0 {
					t.Fatalf("got %d confirmations while the phones cannot be read", len(seen))
				}
				r.unlisted.Store(false)
				advance(t, time.Minute)
				if seen := r.confirmations(); len(seen) != 1 || seen[0].path != address {
					t.Fatalf("got %+v, want one confirmation of the phone that was saved", seen)
				}
			})
		})
	}
}

func TestARegistrationThatCannotReadThePhonesChangesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &relayRun{always: http.StatusMethodNotAllowed}
		r.start(t, nil)
		defer r.stop()
		registerPhones(t, r, 16)
		r.confirmations()
		registered := slices.Clone(r.devices)
		r.failing.Store(2)
		if err := r.notifier.Register(t.Context(), newPhone(t).device(relayAddress)); err == nil {
			t.Fatal("the phone was told that it is registered")
		}
		if !slices.Equal(r.devices, registered) {
			t.Fatalf("the refused registration left %+v", r.devices)
		}
		advance(t, time.Minute)
		if seen := r.confirmations(); len(seen) != 16 {
			t.Fatalf("got %d confirmations, want one for each of the 16 phones", len(seen))
		}
		advance(t, 10*time.Minute-time.Second)
		if seen := r.confirmations(); len(seen) != 0 {
			t.Fatalf("the refused registration started the retries over: %d confirmations", len(seen))
		}
	})
}

func TestFailedReadsDoNotLetRemovedPhonesPileUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &relayRun{always: http.StatusMethodNotAllowed}
		r.start(t, nil)
		defer r.stop()
		registerPhones(t, r, 16)
		advance(t, 2*time.Hour)
		r.unlistedAfterSave = true
		owner := newPhone(t)
		for i := range 200 {
			if err := r.notifier.Register(t.Context(), owner.device(fmt.Sprintf("%s/later/%d", relayAddress, i))); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			r.unlisted.Store(false)
			r.notifier.RenewSession(t.Context(), "other", "another")
			synctest.Wait()
		}
		r.confirmations()
		r.listings.Store(0)
		advance(t, 6*time.Hour)
		if seen := r.confirmations(); len(seen) != 3*16 {
			t.Fatalf("got %d confirmations, want three for each of the 16 phones that are left", len(seen))
		}
		if got := r.listings.Load(); got > 3*16+1 {
			t.Fatalf("the phones were read %d times for 48 confirmations", got)
		}
	})
}

func TestALateListingLeavesWaitingRetriesAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &relayRun{always: http.StatusMethodNotAllowed}
		r.unlisted.Store(true)
		r.start(t, nil)
		defer r.stop()
		r.unlisted.Store(false)
		advance(t, 50*time.Second)
		if err := r.notifier.Register(t.Context(), newPhone(t).device(relayAddress)); err != nil {
			t.Fatal(err)
		}
		if seen := r.confirmations(); len(seen) != 1 {
			t.Fatalf("got %d confirmations for a new phone, want 1", len(seen))
		}
		advance(t, 59*time.Second)
		if seen := r.confirmations(); len(seen) != 0 {
			t.Fatalf("the late listing led to %d confirmations", len(seen))
		}
		advance(t, time.Second)
		if seen := r.confirmations(); len(seen) != 1 {
			t.Fatalf("got %d confirmations after a minute, want 1", len(seen))
		}
		advance(t, 10*time.Minute-time.Second)
		if seen := r.confirmations(); len(seen) != 0 {
			t.Fatalf("the late listing started the retries over: %d confirmations", len(seen))
		}
		advance(t, time.Second)
		if seen := r.confirmations(); len(seen) != 1 {
			t.Fatalf("got %d confirmations after ten more minutes, want 1", len(seen))
		}
	})
}

func TestARemovedPhoneDoesNotHurryTheRetryOfAnother(t *testing.T) {
	for name, left := range map[string][]string{"no phone is left": nil, "one phone is left": {relayAddress}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				turns := make(chan struct{}, 1)
				r := &relayRun{always: http.StatusMethodNotAllowed}
				r.start(t, turns)
				defer r.stop()
				refuseAndRemovePhones(t, r, 16-len(left))
				advance(t, 10*time.Second)
				for _, address := range left {
					if err := r.notifier.Register(t.Context(), newPhone(t).device(address)); err != nil {
						t.Fatal(err)
					}
				}
				advance(t, 49*time.Second)
				r.confirmations()
				hold := make(chan struct{})
				busy := &relayRun{hold: hold}
				busy.start(t, turns, newPhone(t).device(relayAddress))
				defer busy.stop()
				advance(t, time.Second)
				r.unsaved = true
				if err := r.notifier.Register(t.Context(), newPhone(t).device(relayAddress+"/unsaved")); err == nil {
					t.Fatal("the phone was told that it is registered")
				}
				close(hold)
				if seen := r.confirmations(); len(seen) != 0 {
					t.Fatalf("got %d confirmations before the minute was over", len(seen))
				}
				advance(t, 10*time.Second)
				if seen := r.confirmations(); len(seen) != len(left) {
					t.Fatalf("got %d confirmations after a minute, want %d", len(seen), len(left))
				}
			})
		})
	}
}

func refuseAndRemovePhones(t *testing.T, r *relayRun, total int) {
	t.Helper()
	owner := newPhone(t)
	for i := range total {
		gone := owner.device(fmt.Sprintf("%s/%d", relayAddress, i))
		if err := r.notifier.Register(t.Context(), gone); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := r.notifier.Forget(t.Context(), gone.Endpoint, gone.SessionID); err != nil {
			t.Fatal(err)
		}
	}
	r.confirmations()
}

func registerPhones(t *testing.T, r *relayRun, total int) {
	t.Helper()
	owner := newPhone(t)
	for i := range total {
		device := owner.device(fmt.Sprintf("%s/%d", relayAddress, i))
		if err := r.notifier.Register(t.Context(), device); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
	}
}

func TestAccountsShareTheTurnsToConfirm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turns := make(chan struct{}, 2)
		hold := make(chan struct{})
		var accounts []*relayRun
		for range 5 {
			r := &relayRun{hold: hold}
			r.start(t, turns, newPhone(t).device(relayAddress), newPhone(t).device(relayAddress+"/second"))
			defer r.stop()
			accounts = append(accounts, r)
		}
		count := func() (total int) {
			for _, r := range accounts {
				total += len(r.confirmations())
			}
			return total
		}
		if got := count(); got != 2 {
			t.Fatalf("%d confirmations at once, want 2", got)
		}
		close(hold)
		if got := count(); got != 8 {
			t.Fatalf("%d confirmations after the first two, want the other 8", got)
		}
	})
}
