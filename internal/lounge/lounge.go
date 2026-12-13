package lounge

import (
	"context"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

const (
	skippedTaken  = "blabbrr already has a network with this name"
	progressEvery = 100_000
)

type Report struct {
	User       string
	HasHistory bool
	Networks   []NetworkReport
	Lines      int
	Unreadable int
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

type seat struct {
	index   int
	id      domain.NetworkID
	buffers map[string]domain.BufferID
}

type Request struct {
	Database string
	Home     string
	User     string
	Progress func(lines int)
}

func Import(ctx context.Context, request Request) (Report, error) {
	source, err := load(request.Home, request.User)
	if err != nil {
		return Report{}, err
	}
	var report Report
	err = history.Offline(ctx, request.Database, func(ctx context.Context, batch *history.Batch) error {
		report = Report{User: source.user, HasHistory: source.log != ""}
		seats, err := place(ctx, batch, source.networks, &report)
		if err != nil || !report.HasHistory {
			return err
		}
		report.Unreadable, err = readLog(ctx, source.log, func(line loggedLine) error {
			seated, known := seats[line.network]
			if !known {
				return nil
			}
			buffer, err := seated.buffer(ctx, batch, line)
			if err != nil {
				return err
			}
			line.draft.Buffer = buffer
			if err := batch.Append(ctx, line.draft); err != nil {
				return err
			}
			report.Networks[seated.index].Lines++
			report.Lines++
			if request.Progress != nil && report.Lines%progressEvery == 0 {
				request.Progress(report.Lines)
			}
			return nil
		})
		return err
	})
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

func place(ctx context.Context, batch *history.Batch, networks []network, report *Report) (map[string]*seat, error) {
	taken, err := batch.NetworkNames(ctx)
	if err != nil {
		return nil, err
	}
	seats := make(map[string]*seat, len(networks))
	for index, each := range networks {
		entry := NetworkReport{Name: each.config.Name, Channels: len(each.config.Channels), Notes: each.notes}
		switch {
		case each.invalid != "":
			entry.Skipped, entry.Notes = each.invalid, nil
		case slices.ContainsFunc(taken, func(name string) bool { return strings.EqualFold(name, each.config.Name) }):
			entry.Skipped, entry.Notes = skippedTaken, nil
		default:
			seated, err := sit(ctx, batch, each)
			if err != nil {
				return nil, err
			}
			seated.index = index
			if each.uuid != "" {
				seats[each.uuid] = seated
			}
		}
		report.Networks = append(report.Networks, entry)
	}
	return seats, nil
}

func sit(ctx context.Context, batch *history.Batch, each network) (*seat, error) {
	id, err := batch.AddNetwork(ctx, each.config)
	if err != nil {
		return nil, err
	}
	seated := &seat{id: id, buffers: make(map[string]domain.BufferID)}
	for _, channel := range each.config.Channels {
		if _, err := seated.open(ctx, batch, history.BufferDraft{Name: channel.Name, Kind: domain.BufferChannel, Muted: channel.Muted}); err != nil {
			return nil, err
		}
	}
	for _, query := range each.queries {
		if _, err := seated.open(ctx, batch, history.BufferDraft{Name: query.Name, Kind: domain.BufferQuery, Muted: query.Muted}); err != nil {
			return nil, err
		}
	}
	return seated, nil
}

func (s *seat) open(ctx context.Context, batch *history.Batch, draft history.BufferDraft) (domain.BufferID, error) {
	folded := domain.Fold(draft.Name)
	if id, opened := s.buffers[folded]; opened {
		return id, nil
	}
	draft.Network = s.id
	id, err := batch.AddBuffer(ctx, draft)
	if err != nil {
		return 0, err
	}
	s.buffers[folded] = id
	return id, nil
}

func (s *seat) buffer(ctx context.Context, batch *history.Batch, line loggedLine) (domain.BufferID, error) {
	draft := history.BufferDraft{Name: line.channel, Kind: domain.BufferQuery}
	switch {
	case domain.IsChannelName(line.channel):
		draft.Kind, draft.Closed = domain.BufferChannel, true
	case line.draft.Kind == domain.KindNotice:
		draft.Name, draft.Kind = domain.ServerBufferName, domain.BufferServer
	case !line.draft.Self && domain.Fold(line.draft.Nick) == domain.Fold(line.channel):
		draft.Name = line.draft.Nick
	}
	return s.open(ctx, batch, draft)
}
