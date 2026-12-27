package history

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

func TestOldMessagesArriveAsReadAndKeepTheirHighlight(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	ping := func(minute int, text string) Draft {
		draft := line(room, minute, "zeph", text)
		draft.Highlight = true
		return draft
	}
	live := b.say(t, line(room, 500, "zeph", "live"), ping(501, "live ping"))
	var old []Draft
	for minute := range 300 {
		old = append(old, ping(minute, "old ping "+strconv.Itoa(minute)))
	}
	b.stage(t, room, "", "end", old...)
	b.settle(t)
	check := func(when string, unread, mentions int) {
		t.Helper()
		buffer, err := b.reader.Buffer(t.Context(), room)
		if err != nil {
			t.Fatal(err)
		}
		if buffer.Unread != unread || buffer.Mentions != mentions || buffer.Newest != live[1].ID {
			t.Fatalf("%s the chat shows %d unread and %d mentions with newest %d", when, buffer.Unread, buffer.Mentions, buffer.Newest)
		}
	}
	for done := false; !done; {
		step, err := b.store.PlaceBackfill(t.Context(), b.network)
		if err != nil {
			t.Fatal(err)
		}
		done = step.Done
		check("during the import", 2, 1)
		if _, err := b.store.SetRead(t.Context(), room, domain.ReadChange{From: live[0].ID}); err != nil {
			t.Fatal(err)
		}
		check("after marking the first live line unread", 2, 1)
	}
	total, err := b.reader.UnreadMentions(t.Context())
	if err != nil || total != 1 {
		t.Fatalf("%d unread mentions in total: %v", total, err)
	}
	all, err := b.reader.Mentions(t.Context(), 0, 400)
	if err != nil || len(all) != 301 {
		t.Fatalf("%d mentions listed: %v", len(all), err)
	}
}

func TestOldMessagesNeverLowerAReadMark(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	live := b.say(t, line(room, 500, "zeph", "live"), line(room, 501, "zeph", "more"))
	if _, err := b.store.SetRead(t.Context(), room, domain.ReadChange{UpTo: live[1].ID}); err != nil {
		t.Fatal(err)
	}
	b.stage(t, room, "", "end", line(room, 1, "oak", "old"))
	b.settle(t)
	finished := b.place(t)
	if len(finished) != 1 || finished[0].ReadUpTo != live[1].ID || finished[0].Unread != 0 || finished[0].HistoryVersion != 1 || finished[0].ExpiredThrough != 0 {
		t.Fatalf("the finished chat is %+v", finished)
	}
}

func TestOldRepliesPointAtTheirMessage(t *testing.T) {
	b := openReserved(t)
	room, other := b.open(t, b.network, "#room"), b.open(t, b.network, "#other")
	said := func(buffer domain.BufferID, minute int, text, msgid, replyTo string) Draft {
		draft := line(buffer, minute, "ivy", text)
		draft.MsgID, draft.Origin.ReplyTo = msgid, replyTo
		draft.Reply.MsgID = replyTo
		return draft
	}
	b.say(t, said(room, 900, "live answer", "live", "asked"), said(room, 901, "live lost", "", "gone"))
	b.stage(t, other, "", "end", said(other, 2, "same id elsewhere", "asked", ""))
	lines := []Draft{said(room, 0, "first use", "asked", ""), said(room, 1, "question", "asked", ""), said(room, 2, "answer", "answered", "asked"), said(room, 3, "lost", "", "gone")}
	for minute := range 200 {
		lines = append(lines, said(room, 10+minute, "chatter", "", ""))
	}
	b.stage(t, room, "", "end", append(lines, said(room, 800, "late answer", "", "answered"))...)
	b.settle(t)
	b.place(t)
	page, err := b.reader.Page(t.Context(), room, Latest(), 400)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"answer": "question", "late answer": "answer", "live answer": "question", "lost": "", "live lost": ""}
	for _, m := range page.Messages {
		snippet, watched := want[m.Text]
		if !watched {
			continue
		}
		delete(want, m.Text)
		switch {
		case snippet == "" && m.Reply != nil, snippet != "" && (m.Reply == nil || m.Reply.Snippet != snippet || m.Reply.Certainty != domain.ReplyTagged):
			t.Errorf("%q points at %+v, want %q", m.Text, m.Reply, snippet)
		}
	}
	if len(want) != 0 {
		t.Fatalf("never saw %v", want)
	}
}

func TestALateReplyInABusyChatPointsAtItsOldMessage(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	question := line(room, 0, "oak", "question")
	question.MsgID = "asked"
	var live []Draft
	for i := range comparedAtOnce {
		live = append(live, line(room, 10+i, "zeph", "chatter "+strconv.Itoa(i)))
	}
	answer := line(room, 10+comparedAtOnce, "ivy", "answer")
	answer.Origin.ReplyTo, answer.Reply.MsgID = question.MsgID, question.MsgID
	b.say(t, append(live, answer)...)
	b.stage(t, room, "", "end", question)
	b.settle(t)
	b.place(t)
	b.pointsAt(t, room, "answer", "question")
}

func TestALiveReplyDuringTheImportPointsAtItsOldMessage(t *testing.T) {
	for _, moment := range []string{"fetched", "partly placed"} {
		t.Run(moment, func(t *testing.T) {
			b := openReserved(t)
			room, other := b.open(t, b.network, "#room"), b.open(t, b.network, "#other")
			question, elsewhere := line(room, 1, "oak", "question"), line(other, 0, "oak", "same id elsewhere")
			question.MsgID, elsewhere.MsgID = "asked", "asked"
			answer := line(room, 900, "ivy", "answer")
			answer.Origin.ReplyTo, answer.Reply.MsgID = "asked", "asked"
			old := []Draft{question}
			for i := range placedPerStep {
				old = append(old, line(room, 10+i, "zeph", "chatter"))
			}
			b.stage(t, other, "", "end", elsewhere)
			b.stage(t, room, "", "end", old...)
			if moment == "fetched" {
				b.say(t, answer)
			}
			b.settle(t)
			if step, err := b.store.PlaceBackfill(t.Context(), b.network); err != nil || step.Done {
				t.Fatalf("the first step gave %+v: %v", step, err)
			}
			if moment == "partly placed" {
				b.say(t, answer)
			}
			b.place(t)
			b.pointsAt(t, room, "answer", "question")
		})
	}
}

func TestAnOldReplyPointsAtItsLiveMessage(t *testing.T) {
	b := openReserved(t)
	room, other := b.open(t, b.network, "#room"), b.open(t, b.network, "#other")
	question, elsewhere := line(room, 1, "oak", "question"), line(other, 1, "oak", "same id elsewhere")
	question.MsgID, elsewhere.MsgID = "asked", "asked"
	answer := line(room, 2, "ivy", "answer")
	answer.MsgID, answer.Origin.ReplyTo = "answered", "asked"
	b.say(t, elsewhere, question, line(room, 3, "zeph", "live"))
	b.stage(t, room, "", "end", line(room, 0, "zeph", "old"), question, answer)
	b.settle(t)
	b.place(t)
	b.pointsAt(t, room, "answer", "question")
	if got, want := b.texts(t, room), []string{"old", "answer", "question", "live"}; !slices.Equal(got, want) {
		t.Fatalf("the chat reads %q, want %q", got, want)
	}
}

func TestDeletedChatsLeaveTheirOldMessagesOut(t *testing.T) {
	b := openReserved(t)
	kept, gone := b.open(t, b.network, "#kept"), b.open(t, b.network, "ivy")
	b.stage(t, kept, "", "end", line(kept, 1, "oak", "kept one"), line(kept, 3, "oak", "kept two"))
	b.stage(t, gone, "", "end", line(gone, 2, "ivy", "gone"))
	b.settle(t)
	if _, err := b.store.CloseQuery(t.Context(), gone); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.BeginDeletion(t.Context(), gone, SojuMark{}, 0); err != nil {
		t.Fatal(err)
	}
	if finished := b.place(t); len(finished) != 1 || finished[0].ID != kept {
		t.Fatalf("finished %+v", finished)
	}
	for more := true; more; {
		var err error
		if more, err = b.store.DeleteStep(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.texts(t, kept); !slices.Equal(got, []string{"kept one", "kept two"}) {
		t.Fatalf("the kept chat reads %q", got)
	}
	verifyCopy(t, b.rooms)
}

func TestABackfillKeepsToItsOrder(t *testing.T) {
	b := openReserved(t)
	ctx := t.Context()
	room := b.open(t, b.network, "#room")
	page := BackfillPage{Buffer: room, Through: "one", Lines: []Draft{line(room, 1, "oak", "old")}}
	existing, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.store.StageBackfill(ctx, existing[0].ID, page); !errors.Is(err, ErrNothingReserved) {
		t.Fatalf("a network from before the ranges answered %v", err)
	}
	if _, err := b.reader.Backfill(ctx, existing[0].ID); !errors.Is(err, ErrNothingReserved) {
		t.Fatalf("a network from before the ranges answered %v", err)
	}
	if _, err := b.store.PlaceBackfill(ctx, b.network); !errors.Is(err, ErrBackfillUnsettled) {
		t.Fatalf("placing before settling answered %v", err)
	}
	elsewhere := page
	elsewhere.Buffer = b.lounge
	if err := b.store.StageBackfill(ctx, b.network, elsewhere); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a chat of another network answered %v", err)
	}
	if err := b.store.StageBackfill(ctx, b.network, page); err != nil {
		t.Fatal(err)
	}
	if err := b.store.StageBackfill(ctx, b.network, page); !errors.Is(err, ErrBackfillMoved) {
		t.Fatalf("the same page twice answered %v", err)
	}
	state, err := b.reader.Backfill(ctx, b.network)
	if err != nil || state.Stage != BackfillFetching || state.Staged != 1 || state.Fetched[room].Through != "one" {
		t.Fatalf("the backfill stands at %+v: %v", state, err)
	}
	joined := line(room, 5, "ivy", "")
	joined.Kind = domain.KindJoin
	if err := b.store.StageBackfill(ctx, b.network, BackfillPage{Buffer: room, After: state.Fetched[room], Through: "two", Lines: []Draft{joined}}); !errors.Is(err, ErrNotConversational) {
		t.Fatalf("a join among the old messages answered %v", err)
	}
	page.After = BackfillPlace{Through: "one"}
	if err := b.store.StageBackfill(ctx, b.network, page); !errors.Is(err, ErrBackfillMoved) {
		t.Fatalf("a page after a place that nobody read answered %v", err)
	}
	if err := b.store.SettleBackfill(ctx, b.network); !errors.Is(err, ErrBackfillUnsettled) {
		t.Fatalf("settling before the last page answered %v", err)
	}
	page.After, page.Through, page.Lines = state.Fetched[room], "two", nil
	if err := b.store.StageBackfill(ctx, b.network, page); err != nil {
		t.Fatal(err)
	}
	if err := b.store.SettleBackfill(ctx, b.network); !errors.Is(err, ErrBackfillUnsettled) {
		t.Fatalf("settling after a page that only moved on answered %v", err)
	}
	b.settle(t)
	b.settle(t)
	if state, err = b.reader.Backfill(ctx, b.network); err != nil {
		t.Fatal(err)
	}
	page.After = state.Fetched[room]
	if err := b.store.StageBackfill(ctx, b.network, page); !errors.Is(err, ErrBackfillMoved) {
		t.Fatalf("a page after settling answered %v", err)
	}
	b.place(t)
	b.settle(t)
	if step, err := b.store.PlaceBackfill(ctx, b.network); err != nil || !step.Done || step.Placed != 0 {
		t.Fatalf("placing again gave %+v: %v", step, err)
	}
	if got := b.texts(t, room); !slices.Equal(got, []string{"old"}) {
		t.Fatalf("the chat reads %q", got)
	}
}

func TestManyCallersStageAndPlaceEachMessageOnce(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	const pages, perPage, callers = 6, 100, 12
	run := func(work func() error) {
		t.Helper()
		start := make(chan struct{})
		failures := make([]error, callers)
		var all sync.WaitGroup
		for i := range callers {
			all.Go(func() {
				<-start
				failures[i] = work()
			})
		}
		close(start)
		all.Wait()
		if err := errors.Join(failures...); err != nil {
			t.Fatal(err)
		}
	}
	run(func() error {
		for {
			state, err := b.reader.Backfill(t.Context(), b.network)
			if err != nil {
				return err
			}
			from := state.Fetched[room]
			at, _ := strconv.Atoi(from.Through)
			if at == pages {
				return nil
			}
			page := BackfillPage{Buffer: room, After: from, Through: strconv.Itoa(at + 1)}
			for i := range perPage {
				page.Lines = append(page.Lines, line(room, at*perPage+i, "ivy", "old "+strconv.Itoa(at*perPage+i)))
			}
			if err := b.store.StageBackfill(t.Context(), b.network, page); err != nil && !errors.Is(err, ErrBackfillMoved) {
				return err
			}
		}
	})
	endFetches(t, b.store, b.network)
	var spoken int
	var speaking guard.Mutex
	run(func() error {
		if err := b.store.SettleBackfill(t.Context(), b.network); err != nil {
			return err
		}
		for {
			step, err := b.store.PlaceBackfill(t.Context(), b.network)
			if err != nil {
				return err
			}
			speaking.Lock()
			_, err = b.store.Append(t.Context(), line(room, 10_000+spoken, "zeph", "live "+strconv.Itoa(spoken)))
			spoken++
			speaking.Unlock()
			if err != nil || step.Done {
				return err
			}
		}
	})
	var want []string
	for i := range pages * perPage {
		want = append(want, "old "+strconv.Itoa(i))
	}
	for i := range spoken {
		want = append(want, "live "+strconv.Itoa(i))
	}
	if got := b.texts(t, room); !slices.Equal(got, want) {
		t.Fatalf("the chat has %d lines, want %d in order", len(got), len(want))
	}
	verifyCopy(t, b.rooms)
}

func verifyCopy(t *testing.T, r rooms) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "copy.db")
	if _, err := r.store.writer.ExecContext(t.Context(), "VACUUM INTO ?", path); err != nil {
		t.Fatal(err)
	}
	if err := Verify(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	return path
}

const crashedBackfill = "BLABBRR__TEST_BACKFILL"

func TestAKilledBackfillEndsLikeAnUninterruptedOne(t *testing.T) {
	if path := os.Getenv(crashedBackfill); path != "" {
		limit, err := strconv.Atoi(os.Getenv(crashedBackfill + "_STEPS"))
		if err != nil {
			t.Fatal(err)
		}
		runBackfill(t, path, limit)
		return
	}
	base := filepath.Join(t.TempDir(), "base.db")
	seedBackfill(t, base)
	finish := func(name string, run func(path string)) []string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name+".db")
		data, err := os.ReadFile(base)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil { //nolint:gosec // G703: the test copies a database in its own temporary folder
			t.Fatal(err)
		}
		run(path)
		if err := Verify(t.Context(), path); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return storedHistory(t, path)
	}
	child := func(path string, steps int) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1") //nolint:gosec // G204: the test runs its own binary again
		cmd.Env = append(os.Environ(), crashedBackfill+"="+path, crashedBackfill+"_STEPS="+strconv.Itoa(steps))
		return cmd
	}
	want := finish("whole", func(path string) { runBackfill(t, path, 0) })
	stepped := finish("stepped", func(path string) {
		for range 200 {
			if err := child(path, 1).Run(); err == nil {
				return
			}
		}
		t.Fatal("the backfill never finished in single steps")
	})
	if !slices.Equal(stepped, want) {
		t.Fatalf("killed after every step: %s", firstDifference(stepped, want))
	}
	killed := finish("killed", func(path string) {
		interrupted := 0
		for wait := 15 * time.Millisecond; ; wait += 2 * time.Millisecond {
			var output bytes.Buffer
			cmd := child(path, 0)
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			kill := time.AfterFunc(wait, func() { _ = cmd.Process.Kill() })
			err := cmd.Wait()
			kill.Stop()
			if err == nil {
				break
			}
			if cmd.ProcessState.Exited() {
				t.Fatalf("the backfill failed: %s", output.String())
			}
			interrupted++
		}
		if interrupted < 5 {
			t.Fatalf("killed only %d times", interrupted)
		}
	})
	if !slices.Equal(killed, want) {
		t.Fatalf("killed at any moment: %s", firstDifference(killed, want))
	}
}

func firstDifference(got, want []string) string {
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			return fmt.Sprintf("row %d is %s, want %s", i, got[i], want[i])
		}
	}
	return fmt.Sprintf("%d rows, want %d", len(got), len(want))
}

func seedBackfill(t *testing.T, path string) {
	t.Helper()
	store := openStore(t, path, Options{})
	b := backfilled{rooms: rooms{store: store, reader: store.Reader()}}
	b.network = b.addNetwork(t, "bouncer")
	for i, name := range []string{"#first", "#second", "ivy"} {
		room := b.open(t, b.network, name)
		talk := backfillTalk(room)
		b.say(t, talk[len(talk)-10-i:]...)
	}
	closeStore(t, store)
}

func backfillTalk(room domain.BufferID) []Draft {
	talk := make([]Draft, 700)
	for i := range talk {
		talk[i] = said(room, i*1700+int(room), "nick"+strconv.Itoa(i%5), "needle "+strconv.Itoa(i))
		talk[i].MsgID = fmt.Sprintf("%d-%d", room, i)
		talk[i].Highlight = i%7 == 0
		if i%9 == 5 {
			talk[i].Origin.ReplyTo = fmt.Sprintf("%d-%d", room, i-5)
		}
	}
	return talk
}

func runBackfill(t *testing.T, path string, limit int) {
	t.Helper()
	ctx := t.Context()
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	steps := 0
	step := func() {
		if steps++; steps == limit {
			self, err := os.FindProcess(os.Getpid())
			if err != nil {
				t.Fatal(err)
			}
			_ = self.Kill()
			select {}
		}
	}
	reader := store.Reader()
	buffers, err := reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state, err := reader.Backfill(ctx, buffers[0].Network)
	if err != nil {
		t.Fatal(err)
	}
	if state.Stage == BackfillUnused || state.Stage == BackfillFetching {
		for _, room := range buffers {
			talk := backfillTalk(room.ID)
			for {
				state, err := reader.Backfill(ctx, room.Network)
				if err != nil {
					t.Fatal(err)
				}
				from := state.Fetched[room.ID]
				at, _ := strconv.Atoi(from.Through)
				if at == len(talk) {
					break
				}
				page := BackfillPage{Buffer: room.ID, After: from, Through: strconv.Itoa(at + 100), Lines: talk[at : at+100]}
				if err := store.StageBackfill(ctx, room.Network, page); err != nil {
					t.Fatal(err)
				}
				step()
			}
		}
		if endFetches(t, store, buffers[0].Network) > 0 {
			step()
		}
		if err := store.SettleBackfill(ctx, buffers[0].Network); err != nil {
			t.Fatal(err)
		}
		step()
	}
	for {
		placed, err := store.PlaceBackfill(ctx, buffers[0].Network)
		if err != nil {
			t.Fatal(err)
		}
		if placed.Done {
			break
		}
		step()
	}
	closeStore(t, store)
}

func storedHistory(t *testing.T, path string) []string {
	t.Helper()
	store := openStore(t, path, Options{})
	var stored []string
	for _, query := range []string{
		`SELECT json_array(id,buffer_id,ts,kind,nick,nick_folded,text,flags,msgid,reply_to,reply_kind,reply_lead,style,role,speaker,cut,userhost,account,command,reply_msgid) FROM message_log ORDER BY id`,
		`SELECT json_array(id,name,read_upto,mentions_upto,read_version,history_version,expired_through,sealed_through) FROM buffers ORDER BY id`,
		`SELECT json_array(network_id,first_id,last_id,lowest_id,stage,staged,placed,skipped) FROM reserved_ids`,
		`SELECT json_array(first_id,last_id) FROM search_ranges ORDER BY first_id`,
		`SELECT json_array((SELECT count(*) FROM backfill_lines),(SELECT count(*) FROM backfill_rooms),(SELECT count(*) FROM backfill_replies))`,
	} {
		rows, err := store.reader.QueryContext(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		found, err := collectText(rows)
		if err != nil {
			t.Fatal(err)
		}
		stored = append(stored, found...)
	}
	closeStore(t, store)
	return stored
}

func TestExistingHistoryIsNotRewrittenOnUpgrade(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	r.say(t, line(r.lounge, 1, "ivy", "one"), line(r.help, 2, "oak", "two"))
	path := filepath.Join(t.TempDir(), "existing.db")
	if _, err := r.store.writer.ExecContext(ctx, `DROP TABLE backfill_replies; DROP TABLE backfill_lines; DROP TABLE backfill_rooms; DROP TABLE reserved_ids;
 DROP TABLE soju_job_chats; DROP TABLE soju_jobs; ALTER TABLE buffers DROP COLUMN added_version; ALTER TABLE buffers DROP COLUMN imported;
 DELETE FROM migrations WHERE script IN ('041_backfill.sql','042_soju_jobs.sql')`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		t.Fatal(err)
	}
	rootPages := func() (page, changes int) {
		t.Helper()
		db, err := openReader(path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.QueryRowContext(ctx, `SELECT rootpage,(SELECT count(*) FROM message_log) FROM sqlite_schema WHERE name='message_log'`).Scan(&page, &changes); err != nil {
			t.Fatal(err)
		}
		return page, changes
	}
	page, count := rootPages()
	store := openStore(t, path, Options{})
	upgraded := rooms{store: store, reader: store.Reader(), lounge: r.lounge, help: r.help}
	if after, rows := rootPages(); after != page || rows != count {
		t.Fatal("the upgrade moved the message table")
	}
	if head, err := upgraded.reader.Head(ctx); err != nil || head != 2 {
		t.Fatalf("the upgrade moved the newest ID to %d: %v", head, err)
	}
	if next := upgraded.say(t, line(r.lounge, 3, "ivy", "three")); next[0].ID != 3 {
		t.Fatalf("the next message has ID %d, want 3", next[0].ID)
	}
	old, err := r.reader.Page(ctx, r.lounge, Latest(), 10)
	if err != nil {
		t.Fatal(err)
	}
	now, err := upgraded.reader.Page(ctx, r.lounge, Before(3), 10)
	if err != nil || !reflect.DeepEqual(now.Messages, old.Messages) {
		t.Fatalf("the upgrade changed %+v into %+v: %v", old.Messages, now.Messages, err)
	}
	b := backfilled{rooms: upgraded}
	b.network = b.addNetwork(t, "added later")
	room := b.open(t, b.network, "#room")
	b.say(t, line(room, 9, "zeph", "live"))
	b.stage(t, room, "", "end", line(room, 5, "oak", "old"))
	b.settle(t)
	b.place(t)
	if got := b.texts(t, room); !slices.Equal(got, []string{"old", "live"}) {
		t.Fatalf("the new chat reads %q", got)
	}
	verifyCopy(t, upgraded)
}

func collectText(rows *sql.Rows) ([]string, error) {
	return collect(rows, func(row *sql.Rows) (string, error) {
		var text string
		return text, row.Scan(&text)
	})
}

func TestOldMessagesStayOfflineAfterAnOfflineImport(t *testing.T) {
	for name, interrupted := range map[string]bool{"at once": false, "resumed": true} {
		t.Run(name, func(t *testing.T) {
			original := openReserved(t)
			room := original.open(t, original.network, "#room")
			neighbor := original
			neighbor.network = original.addNetwork(t, "neighbor")
			next := neighbor.open(t, neighbor.network, "#next")
			original.say(t, line(room, 900, "zeph", "live"), line(next, 901, "zeph", "live next door"))

			b := original.importOffline(t, "ten days old", 10, interrupted)
			page := BackfillPage{Buffer: room, Through: "end", Lines: []Draft{line(room, 700, "oak", "three days old")}}
			if err := b.store.StageBackfill(t.Context(), b.network, page); !errors.Is(err, ErrNothingReserved) {
				t.Fatalf("fetching after an offline import answered %v", err)
			}
			if _, err := b.reader.Backfill(t.Context(), b.network); !errors.Is(err, ErrNothingReserved) {
				t.Fatalf("the network still offers its reserved IDs: %v", err)
			}
			neighbor.store, neighbor.reader = b.store, b.reader
			neighbor.stage(t, next, "", "end", line(next, 1, "oak", "old next door"))
			neighbor.settle(t)
			neighbor.place(t)
			if got, want := b.texts(t, next), []string{"old next door", "live next door"}; !slices.Equal(got, want) {
				t.Fatalf("the other network reads %q, want %q", got, want)
			}

			b = b.importOffline(t, "three days old", 700, false)
			if got, want := b.texts(t, room), []string{"ten days old", "three days old", "live"}; !slices.Equal(got, want) {
				t.Fatalf("the chat reads %q, want %q", got, want)
			}
			b.say(t, line(room, 950, "zeph", "after the import"))
			if got := b.texts(t, room); got[len(got)-1] != "after the import" {
				t.Fatalf("the chat reads %q", got)
			}
		})
	}
}

func TestAnOfflineImportThatAddsNothingKeepsTheReservedIDs(t *testing.T) {
	b := openReserved(t)
	room := b.open(t, b.network, "#room")
	b.say(t, line(room, 900, "oak", "live"))
	b = b.importOffline(t, "live", 900, false)
	b.stage(t, room, "", "end", line(room, 1, "oak", "old"))
	b.settle(t)
	b.place(t)
	if got, want := b.texts(t, room), []string{"old", "live"}; !slices.Equal(got, want) {
		t.Fatalf("the chat reads %q, want %q", got, want)
	}
}
