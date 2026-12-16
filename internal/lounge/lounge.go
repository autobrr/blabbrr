package lounge

import (
	"context"
	"os"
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
	User        string
	HasHistory  bool
	Networks    []NetworkReport
	Lines       int
	Unreadable  int
	Rows        int
	Skipped     int
	Unsupported int
	Unassigned  int
	Unmapped    map[string]int
}

type NetworkReport struct {
	Name     string
	UUID     string
	Rows     int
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
	saved   map[string]domain.BufferID
}

type Request struct {
	Compression *history.CompactOptions
	Database    string
	KeyFile     string
	Home        string
	User        string
	Progress    func(lines int)
	CheckSpace  func(history.ImportSpace) error
}

func Import(ctx context.Context, request Request) (Report, error) {
	source, err := load(request.Home, request.User)
	if err != nil {
		return Report{}, err
	}
	if request.CheckSpace != nil {
		var estimate int64
		if source.log != "" {
			info, err := os.Stat(source.log)
			if err != nil {
				return Report{}, err
			}
			estimate = info.Size()
		}
		if err := request.CheckSpace(history.ImportSpace{Additional: estimate}); err != nil {
			return Report{}, err
		}
	}
	var report Report
	err = history.Offline(ctx, request.Database, request.KeyFile, request.CheckSpace, func(ctx context.Context, batch *history.Batch) error {
		batch.Compression = request.Compression
		report = Report{User: source.user, HasHistory: source.log != ""}
		seats, err := place(ctx, batch, source.networks, &report)
		if err != nil {
			return err
		}
		if !report.HasHistory {
			return nil
		}
		summary, err := readLog(ctx, source.log, func(line loggedLine) error {
			seated, known := seats[line.network]
			if !known {
				report.Skipped++
				return nil
			}
			draft, err := seated.file(ctx, batch, line)
			if err != nil {
				return err
			}
			if err := batch.Append(ctx, draft); err != nil {
				return err
			}
			report.Networks[seated.index].Lines++
			report.Lines++
			if report.Lines%8192 == 0 && request.CheckSpace != nil {
				if err := batch.Flush(ctx); err != nil {
					return err
				}
			}
			if request.Progress != nil && report.Lines%progressEvery == 0 {
				request.Progress(report.Lines)
			}
			return nil
		})
		report.Rows, report.Unreadable, report.Unsupported, report.Unassigned = summary.Rows, summary.Unreadable, summary.Unsupported, summary.Unassigned
		for i, network := range report.Networks {
			report.Networks[i].Rows = summary.Networks[network.UUID]
			delete(summary.Networks, network.UUID)
		}
		report.Unmapped = summary.Networks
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
		entry := NetworkReport{Name: each.config.Name, UUID: each.uuid, Channels: len(each.config.Channels), Notes: each.notes}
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
	seated := &seat{id: id, buffers: make(map[string]domain.BufferID), saved: make(map[string]domain.BufferID)}
	for _, channel := range each.config.Channels {
		if err := seated.save(ctx, batch, history.BufferDraft{Name: channel.Name, Kind: domain.BufferChannel, Muted: channel.Muted}); err != nil {
			return nil, err
		}
	}
	for _, query := range each.queries {
		if err := seated.save(ctx, batch, history.BufferDraft{Name: query.Name, Kind: domain.BufferQuery, Muted: query.Muted}); err != nil {
			return nil, err
		}
	}
	return seated, nil
}

func (s *seat) save(ctx context.Context, batch *history.Batch, draft history.BufferDraft) error {
	id, err := s.open(ctx, batch, draft)
	if err != nil {
		return err
	}
	if _, taken := s.saved[loggedName(draft.Name)]; !taken {
		s.saved[loggedName(draft.Name)] = id
	}
	return nil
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

func (s *seat) file(ctx context.Context, batch *history.Batch, line loggedLine) (history.Draft, error) {
	draft, logged, into := line.draft, line.channel, history.BufferDraft{Name: line.channel, Kind: domain.BufferQuery}
	switch {
	case domain.IsChannelName(line.channel):
		into.Kind, into.Closed = domain.BufferChannel, true
	case draft.Kind == domain.KindNotice:
		logged, into.Name, into.Kind = domain.ServerBufferName, domain.ServerBufferName, domain.BufferServer
		draft.Highlight = false
	case !draft.Self && loggedName(draft.Nick) == loggedName(line.channel):
		into.Name = draft.Nick
	}
	id, opened := s.buffers[domain.Fold(logged)]
	if !opened {
		id, opened = s.saved[loggedName(logged)]
	}
	if !opened {
		var err error
		if id, err = s.open(ctx, batch, into); err != nil {
			return history.Draft{}, err
		}
	}
	s.buffers[domain.Fold(logged)] = id
	draft.Buffer = id
	return draft, nil
}

func loggedName(name string) string {
	return strings.Map(func(letter rune) rune {
		switch letter {
		case 'ς':
			return 'σ'
		case '\u0307':
			return -1
		}
		return letter
	}, domain.Fold(name))
}
