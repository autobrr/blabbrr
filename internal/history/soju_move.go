package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
)

var (
	ErrMoveRunning = errors.New("history: this network is already moving off soju")
	ErrMoveChanged = errors.New("history: the move of this network is at another step")
	ErrMoveSealed  = errors.New("history: the login of a move cannot be read with the current encryption key")
)

type MovePlan struct {
	Config domain.NetworkConfig
	// Losing names the channels that the person moves without, if the server keeps them out.
	Losing []string
	// OldMessages is set when the move has to bring all old messages first.
	OldMessages bool
	// Since holds the channels that the person joined and left after they asked for the move, in that order.
	Since []ChannelChange
}

type ChannelChange struct {
	Name string `json:"name"`
	Left bool   `json:"left,omitzero"`
}

type MoveRecord struct {
	domain.SojuMove
	Source string
	// Owed is set while soju has the network paused because blabbrr asked for it.
	Owed bool
	plan string
}

func (m MoveRecord) refusedResume() bool { return m.State == domain.MoveFailed && m.Paused && m.Owed }

type storedMove struct {
	Config domain.NetworkConfig          `json:"config"`
	Sealed map[domain.SecretField]string `json:"sealed,omitempty"`
	Losing []string                      `json:"losing,omitempty"`
	Since  []ChannelChange               `json:"since,omitempty"`

	OldMessages bool `json:"oldMessages,omitzero"`
}

var moveSteps = map[domain.SojuMoveState][]domain.SojuMoveState{
	domain.MoveWaiting:    {domain.MoveChecking, domain.MoveFailed},
	domain.MoveChecking:   {domain.MovePausing, domain.MoveFailed},
	domain.MovePausing:    {domain.MoveFetching, domain.MoveReturning},
	domain.MoveFetching:   {domain.MoveConnecting, domain.MoveReturning},
	domain.MoveConnecting: {domain.MoveMoved, domain.MoveReturning},
	domain.MoveReturning:  {domain.MoveFailed},
	domain.MoveMoved:      nil,
	domain.MoveFailed:     nil,
}

func moveScope(network domain.NetworkID, field domain.SecretField) encryption.Scope {
	return encryption.Scope{Table: "soju_moves", Column: "plan.sealed." + string(field), Row: strconv.FormatInt(int64(network), 10)}
}

func sealMove(keys *encryption.Keyring, network domain.NetworkID, plan MovePlan) (string, error) {
	stored := storedMove{Config: plan.Config, Losing: plan.Losing, Since: plan.Since, OldMessages: plan.OldMessages, Sealed: make(map[domain.SecretField]string)}
	fields := plan.Config.Secrets.Fields()
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		sealed, err := keys.Seal(moveScope(network, field), fields[field])
		if err != nil {
			return "", fmt.Errorf("could not encrypt %s of a move: %w", field.Describe(), err)
		}
		stored.Sealed[field] = sealed
	}
	return encodeMove(network, stored)
}

func encodeMove(network domain.NetworkID, stored storedMove) (string, error) {
	blob, err := json.Marshal(stored)
	if err != nil {
		return "", fmt.Errorf("encode the move of network %d: %w", network, err)
	}
	return string(blob), nil
}

func decodeMove(network domain.NetworkID, blob string) (storedMove, error) {
	var stored storedMove
	if err := json.Unmarshal([]byte(blob), &stored); err != nil {
		return stored, fmt.Errorf("decode the move of network %d: %w", network, err)
	}
	return stored, nil
}

const sojuMoves = `SELECT network_id,state,reason,untrusted,source,fetched,paused,owed,channels,plan FROM soju_moves`

func scanSojuMove(row interface{ Scan(dest ...any) error }) (MoveRecord, error) {
	var move MoveRecord
	var channels string
	if err := row.Scan(&move.Network, &move.State, &move.Reason, &move.Untrusted, &move.Source, &move.Fetched, &move.Paused, &move.Owed, &channels, &move.plan); err != nil {
		return move, err
	}
	move.RefusedResume = move.refusedResume()
	return move, json.Unmarshal([]byte(channels), &move.Channels)
}

// SojuMoves lists the moves in the order they run.
func (r *Reader) SojuMoves(ctx context.Context) ([]MoveRecord, error) {
	rows, err := r.db.QueryContext(ctx, sojuMoves+` ORDER BY position`)
	if err != nil {
		return nil, fmt.Errorf("list the moves off soju: %w", err)
	}
	moves, err := collect(rows, func(row *sql.Rows) (MoveRecord, error) { return scanSojuMove(row) })
	if err != nil {
		return nil, fmt.Errorf("list the moves off soju: %w", err)
	}
	return moves, nil
}

func (r *Reader) SojuMove(ctx context.Context, network domain.NetworkID) (MoveRecord, error) {
	return loadSojuMove(ctx, r.db, network)
}

func loadSojuMove(ctx context.Context, db queryer, network domain.NetworkID) (MoveRecord, error) {
	move, err := scanSojuMove(db.QueryRowContext(ctx, sojuMoves+` WHERE network_id=?`, network))
	if errors.Is(err, sql.ErrNoRows) {
		return MoveRecord{}, ErrNotFound
	}
	if err != nil {
		return MoveRecord{}, fmt.Errorf("read the move of network %d: %w", network, err)
	}
	return move, nil
}

// SojuMovePlan decrypts what a running move was asked to do. A move that ended has no plan.
func (s *Store) SojuMovePlan(ctx context.Context, network domain.NetworkID) (MovePlan, error) {
	move, err := loadSojuMove(ctx, s.writer, network)
	if err != nil {
		return MovePlan{}, err
	}
	if move.plan == "" {
		return MovePlan{}, ErrMoveChanged
	}
	stored, err := decodeMove(network, move.plan)
	if err != nil {
		return MovePlan{}, err
	}
	plan := MovePlan{Config: stored.Config, Losing: stored.Losing, Since: stored.Since, OldMessages: stored.OldMessages}
	for field, sealed := range stored.Sealed {
		plain, err := s.keys.Open(moveScope(network, field), sealed)
		if err != nil {
			return MovePlan{}, fmt.Errorf("%w: %w", ErrMoveSealed, err)
		}
		plan.Config.Secrets.Put(field, plain)
	}
	return plan, nil
}

type SojuMoveRequest struct {
	Network domain.NetworkID
	Add     domain.NetworkConfig
	Source  string
	Plan    MovePlan
}

type QueuedSojuMove struct {
	Move    domain.SojuMove
	Added   *domain.Network
	History *domain.SojuJob
}

func (s *Store) QueueSojuMoves(ctx context.Context, requests ...SojuMoveRequest) ([]QueuedSojuMove, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin queueing moves off soju: %w", err)
	}
	defer rollback(tx)
	queued := make([]QueuedSojuMove, 0, len(requests))
	for _, request := range requests {
		move, err := s.queueSojuMove(ctx, tx, request)
		if err != nil {
			return nil, err
		}
		queued = append(queued, move)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit moves off soju: %w", err)
	}
	return queued, nil
}

func (s *Store) queueSojuMove(ctx context.Context, tx *sql.Tx, request SojuMoveRequest) (QueuedSojuMove, error) {
	var queued QueuedSojuMove
	network := request.Network
	if network == 0 {
		added, err := writeNetwork(ctx, tx, s.keys, 0, request.Add, "")
		if err != nil {
			return queued, err
		}
		network, queued.Added = added.ID, &added
		if err := reserveIDs(ctx, tx, network); err != nil {
			return queued, err
		}
	}
	if request.Plan.OldMessages {
		if err := queueSojuJob(ctx, tx, network); err != nil {
			return queued, err
		}
		job, err := loadSojuJob(ctx, tx, network)
		if err != nil {
			return queued, err
		}
		queued.History = &job
	}
	sealed, err := sealMove(s.keys, network, request.Plan)
	if err != nil {
		return queued, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO soju_moves(network_id,position,state,source,plan) VALUES(?1,(SELECT coalesce(max(position),0)+1 FROM soju_moves),?2,?3,?4)
 ON CONFLICT(network_id) DO UPDATE SET position=excluded.position,state=excluded.state,source=excluded.source,plan=excluded.plan,reason='',untrusted='',fetched=0,channels='[]',
 paused=paused AND source=excluded.source,owed=owed AND source=excluded.source WHERE state IN (?5,?6)`,
		network, domain.MoveWaiting, request.Source, sealed, domain.MoveFailed, domain.MoveMoved)
	if err != nil {
		return queued, fmt.Errorf("queue the move of network %d: %w", network, err)
	}
	if rows, err := result.RowsAffected(); err != nil || rows == 0 {
		return queued, errors.Join(ErrMoveRunning, err)
	}
	move, err := loadSojuMove(ctx, tx, network)
	if err != nil {
		return queued, err
	}
	queued.Move = move.SojuMove
	return queued, nil
}

// JoinedBeforeMove tells a move that has not paused the network yet about a new channel.
func (s *Store) JoinedBeforeMove(ctx context.Context, network domain.NetworkID, channel string) error {
	return followMove(ctx, s.writer, network, ChannelChange{Name: channel})
}

func followMove(ctx context.Context, db executor, network domain.NetworkID, change ChannelChange) error {
	blob, err := json.Marshal(change)
	if err != nil {
		return fmt.Errorf("encode the change of channel %q: %w", change.Name, err)
	}
	_, err = db.ExecContext(ctx, `UPDATE soju_moves SET plan=json_set(plan,'$.since',json_insert(coalesce(plan->'$.since','[]'),'$[#]',json(?))) WHERE network_id=? AND state IN (?,?)`,
		string(blob), network, domain.MoveWaiting, domain.MoveChecking)
	if err != nil {
		return fmt.Errorf("follow channel %q in the move of network %d: %w", change.Name, network, err)
	}
	return nil
}

// ChangeSojuMove saves the next step of a move. Its login is gone from the
// database as soon as no later step needs it.
func (s *Store) ChangeSojuMove(ctx context.Context, network domain.NetworkID, plan *MovePlan, change func(*MoveRecord)) (MoveRecord, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return MoveRecord{}, fmt.Errorf("begin updating a move off soju: %w", err)
	}
	defer rollback(tx)
	move, err := s.changeSojuMove(ctx, tx, network, plan, change)
	if err != nil {
		return MoveRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return MoveRecord{}, fmt.Errorf("commit a move off soju: %w", err)
	}
	return move, nil
}

func (s *Store) changeSojuMove(ctx context.Context, tx *sql.Tx, network domain.NetworkID, plan *MovePlan, change func(*MoveRecord)) (MoveRecord, error) {
	move, err := loadSojuMove(ctx, tx, network)
	if err != nil {
		return MoveRecord{}, err
	}
	from := move.State
	change(&move)
	if move.State != from && !slices.Contains(moveSteps[from], move.State) {
		return MoveRecord{}, fmt.Errorf("%w: from %s to %s", ErrMoveChanged, from, move.State)
	}
	if move.State != from {
		move.Fetched = 0
	}
	switch {
	case !move.State.Active(), move.State == domain.MoveReturning:
		move.plan = ""
	case plan != nil:
		if move.plan, err = sealMove(s.keys, network, *plan); err != nil {
			return MoveRecord{}, err
		}
	}
	move.RefusedResume = move.refusedResume()
	if move.Channels == nil {
		move.Channels = []domain.MoveRoom{}
	}
	channels, err := json.Marshal(move.Channels)
	if err != nil {
		return MoveRecord{}, fmt.Errorf("encode the channels of a move: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE soju_moves SET state=?,reason=?,untrusted=?,fetched=?,paused=?,owed=?,channels=?,plan=? WHERE network_id=?`,
		move.State, move.Reason, move.Untrusted, move.Fetched, move.Paused, move.Owed, string(channels), move.plan, network); err != nil {
		return MoveRecord{}, fmt.Errorf("update the move of network %d: %w", network, err)
	}
	return move, nil
}

type MovedNetwork struct {
	Network domain.Network
	Rooms   []domain.Buffer
	// Emptied lists the hidden conversations that only unfinished old messages needed.
	Emptied []domain.BufferID
	Move    domain.SojuMove
	History *domain.SojuJob
}

const movedWithoutHistory = "This network moved before its old messages arrived. Stop blabbrr and run blabbrr import-soju on the server to add them."

// FinishSojuMove puts a network on its direct connection and ends the move in
// one step, so the database never names two sides or none.
func (s *Store) FinishSojuMove(ctx context.Context, network domain.NetworkID, config domain.NetworkConfig, channels []domain.MoveRoom) (MovedNetwork, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return MovedNetwork{}, fmt.Errorf("begin finishing a move: %w", err)
	}
	defer rollback(tx)
	var done MovedNetwork
	if done.Network, done.Rooms, err = s.saveDirect(ctx, tx, network, config); err != nil {
		return MovedNetwork{}, err
	}
	if done.Emptied, err = leaveUnfinishedHistory(ctx, tx, network); err != nil {
		return MovedNetwork{}, err
	}
	move, err := s.changeSojuMove(ctx, tx, network, nil, func(m *MoveRecord) {
		m.State, m.Reason, m.Paused, m.Owed, m.Channels = domain.MoveMoved, "", true, false, channels
	})
	if err != nil {
		return MovedNetwork{}, err
	}
	done.Move = move.SojuMove
	switch job, err := loadSojuJob(ctx, tx, network); {
	case err == nil:
		done.History = &job
	case !errors.Is(err, ErrNotFound):
		return MovedNetwork{}, err
	}
	if err := tx.Commit(); err != nil {
		return MovedNetwork{}, fmt.Errorf("commit a finished move: %w", err)
	}
	return done, nil
}

// leaveUnfinishedHistory drops messages that were fetched but not added. They
// are still in soju, and keeping them here would block the offline import.
func leaveUnfinishedHistory(ctx context.Context, tx *sql.Tx, network domain.NetworkID) ([]domain.BufferID, error) {
	state, err := backfillState(ctx, tx, network)
	if errors.Is(err, ErrNothingReserved) || err == nil && state.Stage == BackfillDone {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if state.Stage == BackfillPlacing {
		return nil, ErrBackfillRunning
	}
	if _, err := tx.ExecContext(ctx, `UPDATE soju_jobs SET state=?1,reason=?2 WHERE network_id=?3 AND state IN (?1,?4,?5)`, domain.SojuFailed, movedWithoutHistory, network, domain.SojuWaiting, domain.SojuFetching); err != nil {
		return nil, fmt.Errorf("explain the missing old messages: %w", err)
	}
	return dropFetched(ctx, tx, network)
}
