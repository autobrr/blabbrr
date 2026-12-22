package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/guard"
)

const slowHash = time.Second

type slowHashes struct {
	slow          atomic.Bool
	mu            guard.Mutex
	running, most int
}

func (s *slowHashes) derive(password, salt []byte, _, _ uint32, _ uint8, _ uint32) []byte {
	if s.slow.Load() {
		s.count(1)
		<-time.After(slowHash)
		s.count(-1)
	}
	key := sha256.Sum256(append(password, salt...))
	return key[:]
}

func (s *slowHashes) count(change int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running += change
	s.most = max(s.most, s.running)
}

func (s *slowHashes) atOnce() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.most
}

type busyServer struct {
	*Accounts
	hashes  *slowHashes
	holder  Holder
	pass    Pass
	waiting sync.WaitGroup
	busy    atomic.Int32
	names   atomic.Int32
}

func whileBusy(t *testing.T, check func(t *testing.T, server *busyServer)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		store, err := control.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "auth.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		}()
		hashes := &slowHashes{}
		server := &busyServer{Accounts: New(store, Options{derive: hashes.derive}), hashes: hashes}
		server.holder, server.pass, err = server.Create(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		hashes.slow.Store(true)
		defer server.waiting.Wait()
		check(t, server)
	})
}

func (s *busyServer) flood(t *testing.T, attempts int) {
	t.Helper()
	for range attempts {
		s.waiting.Go(func() {
			_, _, err := s.SignIn(t.Context(), Credentials{Username: fmt.Sprintf("nobody-%d", s.names.Add(1)), Password: "guess guess"})
			switch {
			case errors.Is(err, ErrBusy):
				s.busy.Add(1)
			case !errors.Is(err, ErrRefused):
				t.Errorf("signing in as nobody gave %v, want ErrRefused or ErrBusy", err)
			}
		})
	}
	synctest.Wait()
}

func TestSignInsUnderUnknownNamesHashOnlyAFewAtOnceAndGiveUpInSeconds(t *testing.T) {
	whileBusy(t, func(t *testing.T, server *busyServer) {
		begin := time.Now()
		server.flood(t, 200)
		server.waiting.Wait()
		if most := server.hashes.atOnce(); most != 2 {
			t.Fatalf("%d hashes ran at once, want 2", most)
		}
		if took := time.Since(begin); took > 5*time.Second+slowHash {
			t.Fatalf("the last answer took %s, want the wait to end after 5s", took)
		}
		if busy := server.busy.Load(); busy < 180 {
			t.Fatalf("%d of 200 attempts were told that the server is busy, want most of them", busy)
		}
	})
}

func TestTheRightPasswordSignsInWhileOthersWait(t *testing.T) {
	whileBusy(t, func(t *testing.T, server *busyServer) {
		server.flood(t, 6)
		begin := time.Now()
		if holder, _, err := server.SignIn(t.Context(), owner); err != nil || holder != server.holder {
			t.Fatalf("the right password behind other sign-ins gave %+v %v", holder, err)
		}
		if took := time.Since(begin); took <= slowHash {
			t.Fatalf("signing in took %s, want it to have waited for its turn", took)
		}
		if most := server.hashes.atOnce(); most != 2 {
			t.Fatalf("%d hashes ran at once, want 2", most)
		}
	})
}

func TestABusyServerAnswersKnownAndUnknownNamesAlikeAndCountsNoFailure(t *testing.T) {
	whileBusy(t, func(t *testing.T, server *busyServer) {
		server.flood(t, 100)
		var took [2]time.Duration
		var asking sync.WaitGroup
		for i, name := range []string{owner.Username, "nobody"} {
			asking.Go(func() {
				begin := time.Now()
				if _, _, err := server.SignIn(t.Context(), Credentials{Username: name, Password: owner.Password}); !errors.Is(err, ErrBusy) {
					t.Errorf("%s gave %v, want ErrBusy", name, err)
				}
				took[i] = time.Since(begin)
			})
		}
		asking.Wait()
		if took[0] != took[1] || took[0] != 5*time.Second {
			t.Fatalf("a known name waited %s and an unknown one %s, want 5s for both", took[0], took[1])
		}
		server.waiting.Wait()
		for range 2 * failuresPerMinute {
			server.flood(t, 100)
			if _, _, err := server.SignIn(t.Context(), owner); !errors.Is(err, ErrBusy) {
				t.Fatalf("the right password gave %v, want ErrBusy", err)
			}
			server.waiting.Wait()
		}
		if _, _, err := server.SignIn(t.Context(), owner); err != nil {
			t.Fatalf("the right password just after the flood gave %v", err)
		}
	})
}

func TestAFullQueueRefusesAtOnceAndACancelledWaitFreesItsPlace(t *testing.T) {
	whileBusy(t, func(t *testing.T, server *busyServer) {
		server.flood(t, visitorHashes+maxWaitingHashes-1)
		leaving, leave := context.WithCancel(t.Context())
		server.waiting.Go(func() {
			if _, _, err := server.SignIn(leaving, owner); !errors.Is(err, context.Canceled) {
				t.Errorf("a cancelled sign-in gave %v, want context.Canceled", err)
			}
		})
		synctest.Wait()
		begin := time.Now()
		if _, _, err := server.SignIn(t.Context(), owner); !errors.Is(err, ErrBusy) || time.Since(begin) != 0 {
			t.Fatalf("a full queue gave %v after %s, want ErrBusy at once", err, time.Since(begin))
		}
		leave()
		synctest.Wait()
		if _, _, err := server.SignIn(t.Context(), owner); !errors.Is(err, ErrBusy) || time.Since(begin) == 0 {
			t.Fatalf("after a wait was cancelled, a sign-in gave %v after %s, want it to wait in the free place", err, time.Since(begin))
		}
	})
}

func TestASignedInUserChangesThePasswordWhileVisitorsWait(t *testing.T) {
	whileBusy(t, func(t *testing.T, server *busyServer) {
		server.flood(t, 200)
		begin := time.Now()
		if _, err := server.ChangePassword(t.Context(), Session{Holder: server.holder}, server.pass, owner.Password, "a new password"); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(begin); took != 2*slowHash {
			t.Fatalf("changing the password took %s, want only its own two hashes", took)
		}
	})
}

func TestANameNoUserCanHaveIsRefusedWithoutAHash(t *testing.T) {
	whileBusy(t, func(t *testing.T, server *busyServer) {
		begin := time.Now()
		if _, _, err := server.SignIn(t.Context(), Credentials{Username: strings.Repeat("x", maxUsernameLength+1), Password: owner.Password}); !errors.Is(err, ErrRefused) || time.Since(begin) != 0 {
			t.Fatalf("a name over the limit gave %v after %s, want ErrRefused at once", err, time.Since(begin))
		}
	})
}

func TestAPasswordThatChangesDuringTheWaitIsTheOneChecked(t *testing.T) {
	whileBusy(t, func(t *testing.T, server *busyServer) {
		server.flood(t, 6)
		next := "a new password"
		for password, want := range map[string]error{owner.Password: ErrRefused, next: nil} {
			server.waiting.Go(func() {
				if _, _, err := server.SignIn(t.Context(), Credentials{Username: owner.Username, Password: password}); !errors.Is(err, want) {
					t.Errorf("signing in with %q gave %v, want %v", password, err, want)
				}
			})
		}
		synctest.Wait()
		if _, err := server.ChangePassword(t.Context(), Session{Holder: server.holder}, server.pass, owner.Password, next); err != nil {
			t.Fatal(err)
		}
	})
}

func TestOneUserTryingFromManyDevicesIsNotSlowedDownByABusyServer(t *testing.T) {
	whileBusy(t, func(t *testing.T, server *busyServer) {
		server.flood(t, 200)
		leaving, leave := context.WithCancel(t.Context())
		for range 2 * failuresPerMinute {
			server.waiting.Go(func() {
				if _, _, err := server.SignIn(t.Context(), owner); err != nil && !errors.Is(err, ErrBusy) {
					t.Errorf("a waiting device got %v, want to get in or ErrBusy", err)
				}
			})
			server.waiting.Go(func() {
				if _, _, err := server.SignIn(leaving, owner); !errors.Is(err, context.Canceled) {
					t.Errorf("a device that left got %v, want context.Canceled", err)
				}
			})
			<-time.After(time.Millisecond)
		}
		leave()
		server.waiting.Wait()
		for range failuresPerMinute {
			if _, _, err := server.SignIn(t.Context(), Credentials{Username: owner.Username, Password: "guess guess"}); !errors.Is(err, ErrRefused) {
				t.Fatalf("a wrong password just after the flood gave %v, want ErrRefused", err)
			}
		}
		if _, _, err := server.SignIn(t.Context(), owner); !errors.Is(err, ErrThrottled) {
			t.Fatalf("after %d wrong passwords the server gave %v, want ErrThrottled", failuresPerMinute, err)
		}
	})
}

func TestConcurrentGuessesStayWithinTheirBudget(t *testing.T) {
	whileBusy(t, func(t *testing.T, server *busyServer) {
		const guesses = 4 * failuresPerMinute
		var refused, throttled atomic.Int32
		var group sync.WaitGroup
		for range guesses {
			group.Go(func() {
				_, _, err := server.SignIn(t.Context(), Credentials{Username: "silt", Password: "guess guess"})
				switch {
				case errors.Is(err, ErrRefused):
					refused.Add(1)
				case errors.Is(err, ErrThrottled):
					throttled.Add(1)
				default:
					t.Errorf("a guess gave %v", err)
				}
			})
		}
		group.Wait()
		if refused.Load() != failuresPerMinute || throttled.Load() != guesses-failuresPerMinute {
			t.Fatalf("%d concurrent guesses were checked %d times and throttled %d times, want %d checks", guesses, refused.Load(), throttled.Load(), failuresPerMinute)
		}
	})
}
