package quassel

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/migrate"
)

const skippedTaken = "blabbrr already has a network with this name"

type Stage int

const (
	StageMeasure Stage = iota
	StageCopy
	StageIndex
)

type Request struct {
	Source      *backlog.QuasselAccount
	Database    string
	KeyFile     string
	Compression *history.CompactOptions
	Workers     int
	Progress    func(stage Stage, done, total int64)
	CheckSpace  func(history.ImportSpace) error
}

type Report struct {
	User        string
	Networks    []NetworkReport
	Lines       int
	Unsupported int
}

type NetworkReport struct {
	Name     string
	Skipped  string
	Channels int
	Lines    int
	Notes    []string
}

func (r Report) Imported() int {
	count := 0
	for _, network := range r.Networks {
		if network.Skipped == "" {
			count++
		}
	}
	return count
}

func Import(ctx context.Context, request Request) (Report, error) {
	progress := request.Progress
	if progress == nil {
		progress = func(Stage, int64, int64) {}
	}
	workers := request.Workers
	if workers == 0 {
		workers = min(max(runtime.GOMAXPROCS(0)/2, 1), MaxWorkers)
	}
	var report Report
	err := history.BulkImport(ctx, history.BulkOptions{
		Path: request.Database, KeyFile: request.KeyFile, Compression: request.Compression, Workers: workers, CheckSpace: request.CheckSpace,
		Indexing: func(done, total int) { progress(StageIndex, int64(done), int64(total)) },
	}, func(ctx context.Context, bulk *history.Bulk) error {
		var err error
		report, err = copyAccount(ctx, bulk, request.Source, workers, progress)
		return err
	})
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

func copyAccount(ctx context.Context, bulk *history.Bulk, source *backlog.QuasselAccount, workers int, progress func(Stage, int64, int64)) (_ Report, err error) {
	existing, err := bulk.NetworkNames(ctx)
	if err != nil {
		return Report{}, err
	}
	report := Report{User: source.User}
	plans := plan(existing, source.Networks, &report)
	if len(plans) == 0 {
		return report, nil
	}
	var rooms []backlog.QuasselRoom
	for _, each := range plans {
		rooms = append(rooms, each.rooms...)
	}
	saved, err := source.History(ctx, rooms, workers, func(done, total int64) { progress(StageMeasure, done, total) })
	if err != nil {
		return Report{}, err
	}
	defer func() { err = errors.Join(err, saved.Close()) }()
	if err := bulk.Begin(ctx, saved.Rows, saved.Bytes); err != nil {
		return Report{}, err
	}
	filed, lines, err := place(ctx, bulk, plans, saved.Rooms)
	if err != nil {
		return Report{}, err
	}
	for id, count := range saved.Rooms {
		report.Unsupported += int(count.Unknown)
		if filed[id] == nil {
			report.Unsupported += int(count.Known)
		}
	}
	copied := int64(0)
	err = bulk.Load(ctx, history.BulkPlan{Lines: lines, Nicks: saved.Nicks}, func(ctx context.Context, emit func(history.BulkLine) error) error {
		return backlog.ReadQuassel(ctx, saved, func(id int64, line history.ArchiveLine) (entry, error) {
			room := filed[id]
			if room == nil || line.Kind == "" {
				return entry{room: room}, nil
			}
			draft := line.Draft
			draft.Buffer = room.buffer
			row, err := history.NewBulkLine(draft, room.ReadThrough != nil && line.ID > *room.ReadThrough)
			return entry{room: room, line: row, supported: true}, err
		}, func(e entry) error {
			if e.room == nil {
				return nil
			}
			if !e.supported {
				report.Unsupported++
				return nil
			}
			report.Networks[e.room.network].Lines++
			report.Lines++
			if copied++; copied%progressEvery == 0 {
				progress(StageCopy, copied, saved.Rows)
			}
			return emit(e.line)
		})
	})
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

const (
	MaxWorkers    = 6
	progressEvery = 1 << 14
)

type entry struct {
	room      *room
	line      history.BulkLine
	supported bool
}

type room struct {
	backlog.QuasselRoom
	network int
	buffer  domain.BufferID
}

type networkPlan struct {
	network
	index int
}

func plan(existing []string, networks []backlog.QuasselNetwork, report *Report) []networkPlan {
	names := make(map[string]bool, len(networks))
	var plans []networkPlan
	for index, saved := range networks {
		each := convert(saved)
		each.config.Name = migrate.NumberName(names, each.config.Name)
		entry := NetworkReport{Name: each.config.Name, Channels: len(each.config.Channels), Notes: each.notes}
		switch {
		case each.invalid != "":
			entry.Skipped, entry.Notes = each.invalid, nil
		case slices.ContainsFunc(existing, func(name string) bool { return strings.EqualFold(name, each.config.Name) }):
			entry.Skipped, entry.Notes = skippedTaken, nil
		default:
			plans = append(plans, networkPlan{network: each, index: index})
		}
		report.Networks = append(report.Networks, entry)
	}
	return plans
}

func place(ctx context.Context, bulk *history.Bulk, plans []networkPlan, counts map[int64]backlog.QuasselCount) (map[int64]*room, map[domain.BufferID]int64, error) {
	filed := make(map[int64]*room)
	lines := make(map[domain.BufferID]int64)
	for _, each := range plans {
		network, err := bulk.AddNetwork(ctx, each.config)
		if err != nil {
			return nil, nil, err
		}
		buffers := make(map[string]domain.BufferID)
		open := func(draft history.BufferDraft) (domain.BufferID, error) {
			folded := domain.Fold(draft.Name)
			if id, opened := buffers[folded]; opened {
				return id, nil
			}
			draft.Network = network
			id, err := bulk.AddBuffer(ctx, draft)
			buffers[folded] = id
			return id, err
		}
		for _, channel := range each.config.Channels {
			if _, err := open(history.BufferDraft{Name: channel.Name, Kind: domain.BufferChannel}); err != nil {
				return nil, nil, err
			}
		}
		for _, source := range each.rooms {
			if source.Kind == "" || counts[source.ID].Known == 0 || domain.Fold(source.Name) == "" || strings.ContainsAny(source.Name, "\x00\r\n") {
				continue
			}
			id, err := open(history.BufferDraft{Name: source.Name, Kind: source.Kind, Closed: source.Kind == domain.BufferChannel})
			if err != nil {
				return nil, nil, err
			}
			filed[source.ID] = &room{QuasselRoom: source, network: each.index, buffer: id}
			lines[id] += counts[source.ID].Known
		}
	}
	return filed, lines, nil
}
