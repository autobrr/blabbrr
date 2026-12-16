package history

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type Archive struct {
	Format         string
	Owner, Network int64
	UUID           string `json:",omitempty"`
	Name, Nick     string
	Rooms          []ArchiveRoom
	Unassigned     int64
	OtherNetworks  int64 `json:",omitzero"`
}

type ArchiveRoom struct {
	ID          int64
	Name        string
	Kind        domain.BufferKind
	ReadThrough *int64
	ReadBefore  *domain.UnixMilli
	Muted       bool
}

type ArchiveLine struct {
	ID int64
	Draft
	original *[32]byte
}

func (l *ArchiveLine) RedactText(display string) {
	l.original = new(sameLine(l.Kind, l.Nick, l.Text, l.MsgID))
	l.Text = display
}

type ArchiveSource interface {
	ReadRoom(context.Context, ArchiveRoom, func(ArchiveLine) error) error
}

type ImportOptions struct {
	Into           domain.NetworkID
	IntoName       string
	Name           string
	Overlap        string
	Skip           domain.Events
	Compress       bool
	AnnounceSource func(string, string) string `json:"-"`
}

func (o ImportOptions) validate() error {
	if o.Into < 0 || o.Into != 0 && (o.Name != "" || o.IntoName != "") || o.IntoName != "" && o.Name != "" {
		return errors.New("choose just one of --into, --into-name or --name")
	}
	if o.Overlap != "" && o.Overlap != "keep" && o.Overlap != "match" {
		return errors.New("choose match or keep for overlapping history")
	}
	if o.Skip&^domain.AllEvents != 0 {
		return errors.New("unknown event selection")
	}
	return nil
}

func (a Archive) validate() error {
	numeric := a.Owner > 0 && a.Network > 0 && a.UUID == ""
	named := a.UUID != "" && a.Owner == 0 && a.Network == 0
	if a.Format == "" || !numeric && !named || len(a.Rooms) == 0 {
		return errors.New("choose a single account and network with saved history")
	}
	names := make(map[string]bool, len(a.Rooms))
	ids := make(map[int64]bool, len(a.Rooms))
	for _, r := range a.Rooms {
		if r.ID <= 0 || ids[r.ID] {
			return errors.New("archive conversation IDs must be positive and unique")
		}
		ids[r.ID] = true
		if r.Kind == "" {
			continue
		}
		name := domain.Fold(r.Name)
		if name == "" || strings.ContainsAny(name, "\x00\r\n") || (r.Kind == domain.BufferServer) != (name == domain.ServerBufferName) {
			return fmt.Errorf("invalid archive conversation %d", r.ID)
		}
		if names[name] {
			return errors.New("several source conversations have the same IRC name. Choose a snapshot without ambiguous names")
		}
		names[name] = true
	}
	return nil
}

type ImportCounts struct {
	Added       int64 `json:"imported"`
	Skipped     int64 `json:"skipped"`
	Existing    int64 `json:"alreadyPresent"`
	Processed   int64 `json:"alreadyProcessed"`
	Unsupported int64 `json:"unsupported"`
}

type ImportReport struct {
	Buffers       int                                 `json:"conversations"`
	NewBuffers    int                                 `json:"newConversations"`
	Scanned       int64                               `json:"scanned"`
	Overlap       int64                               `json:"overlappingRows"`
	Matches       int64                               `json:"possibleMatches"`
	Renumbered    int64                               `json:"renumbered"`
	Estimate      int64                               `json:"estimatedAdditionalBytes"`
	OtherNetworks int64                               `json:"otherNetworks,omitzero"`
	Unassigned    int64                               `json:"unassigned"`
	ByKind        map[domain.MessageKind]ImportCounts `json:"byKind"`
	Total         ImportCounts                        `json:"total"`
}

func (c *ImportCounts) add(other ImportCounts) {
	c.Added += other.Added
	c.Skipped += other.Skipped
	c.Existing += other.Existing
	c.Processed += other.Processed
	c.Unsupported += other.Unsupported
}

func (r *ImportReport) include(other ImportReport) {
	r.Buffers += other.Buffers
	r.NewBuffers += other.NewBuffers
	r.Scanned += other.Scanned
	r.Overlap += other.Overlap
	r.Matches += other.Matches
	r.Renumbered += other.Renumbered
	r.Estimate += other.Estimate
	r.Total.add(other.Total)
	for k, n := range other.ByKind {
		v := r.ByKind[k]
		v.add(n)
		r.ByKind[k] = v
	}
}

func (r *ImportReport) count(kind domain.MessageKind, c ImportCounts) {
	if kind == "" {
		kind = "unsupported"
	}
	r.Scanned++
	v := r.ByKind[kind]
	v.add(c)
	r.ByKind[kind] = v
	r.Total.add(c)
}
