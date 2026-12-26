package backlog_test

import (
	"cmp"
	"errors"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/history"
)

func accountLines(t *testing.T, account *backlog.QuasselAccount) []int64 {
	t.Helper()
	_, lines := accountHistory(t, account)
	ids := make([]int64, 0, len(lines))
	for _, line := range lines {
		ids = append(ids, line.line.ID)
	}
	return ids
}

type roomLine struct {
	room int64
	line history.ArchiveLine
}

func accountHistory(t *testing.T, account *backlog.QuasselAccount) (*backlog.QuasselHistory, []roomLine) {
	t.Helper()
	var rooms []backlog.QuasselRoom
	for _, network := range account.Networks {
		rooms = append(rooms, network.Rooms...)
	}
	saved, err := account.History(t.Context(), rooms, 4, nil)
	if err != nil {
		t.Fatal(err)
	}
	var lines []roomLine
	err = backlog.ReadQuassel(t.Context(), saved, func(room int64, line history.ArchiveLine) (roomLine, error) {
		return roomLine{room: room, line: line}, nil
	}, func(line roomLine) error {
		lines = append(lines, line)
		return nil
	})
	if err := errors.Join(err, saved.Close()); err != nil {
		t.Fatal(err)
	}
	return saved, lines
}

func TestQuasselAccountReadsOnlyTheChosenUser(t *testing.T) {
	file := backlogtest.SQLite(t, backlogtest.QuasselAccount(false))
	account, err := backlog.OpenQuasselAccount(t.Context(), file, "soup")
	if err != nil {
		t.Fatal(err)
	}
	defer account.Close()
	saved, _ := accountHistory(t, account)
	if len(account.Networks) != 3 || saved.Rows != 11 || saved.Bytes == 0 || saved.Rooms[2] != (backlog.QuasselCount{Known: 5, Unknown: 1}) || saved.Nicks["mira"] != 8 {
		t.Fatalf("history = %+v", saved)
	}
	if got, want := accountLines(t, account), []int64{1, 2, 3, 4, 5, 6, 8, 9, 10, 12}; !slices.Equal(got, want) {
		t.Fatalf("lines = %v, want %v", got, want)
	}
}

func TestQuasselAccountSortsByTimeAfterTheClockWentBack(t *testing.T) {
	file := backlogtest.SQLite(t, backlogtest.QuasselAccount(false)+`INSERT INTO backlog VALUES(13,1711850001500,2,1,0,1,'','late');`)
	account, err := backlog.OpenQuasselAccount(t.Context(), file, "1")
	if err != nil {
		t.Fatal(err)
	}
	defer account.Close()
	if got := accountLines(t, account)[:4]; !slices.Equal(got, []int64{1, 2, 13, 3}) {
		t.Fatalf("first lines = %v", got)
	}
}

func TestQuasselAccountSortsManySpans(t *testing.T) {
	file := backlogtest.SQLite(t, `PRAGMA synchronous=OFF;`+backlogtest.QuasselAccount(false)+`
 WITH RECURSIVE sequence(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM sequence WHERE i<120000)
 INSERT INTO backlog SELECT 100+i*2+(i>60000)*9000000,
 1711850410000+i*1000-(i%7=0)*3000-(i%20000=0)*250000000-(i%2)*(i>80000)*90000000,2,1,0,1,'','same' FROM sequence;`)
	account, err := backlog.OpenQuasselAccount(t.Context(), file, "soup")
	if err != nil {
		t.Fatal(err)
	}
	defer account.Close()
	_, lines := accountHistory(t, account)
	seen := make(map[int64]bool, len(lines))
	for i, line := range lines {
		seen[line.line.ID] = true
		if i > 0 && cmp.Or(cmp.Compare(lines[i-1].line.Time, line.line.Time), cmp.Compare(lines[i-1].line.ID, line.line.ID)) >= 0 {
			t.Fatalf("line %d is out of order", line.line.ID)
		}
	}
	if len(lines) != 120010 || len(seen) != len(lines) {
		t.Fatalf("read %d lines, %d of them different", len(lines), len(seen))
	}
}

func TestQuasselAccountAsksWhichUser(t *testing.T) {
	file := backlogtest.SQLite(t, backlogtest.QuasselAccount(false))
	for _, wanted := range []string{"", "nobody", "9"} {
		_, err := backlog.OpenQuasselAccount(t.Context(), file, wanted)
		if choice, ok := errors.AsType[*backlog.QuasselUserError](err); !ok || !slices.Equal(choice.Users, []string{"mira", "soup"}) {
			t.Fatalf("user %q gave %v", wanted, err)
		}
	}
}
