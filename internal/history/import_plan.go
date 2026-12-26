package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type ImportPlan struct {
	Report   ImportReport
	Network  domain.NetworkID
	Name     string
	source   ArchiveSource
	archive  Archive
	options  ImportOptions
	basePath string
	key      string
	labels   importNames
	rooms    []roomPlan
	cutoff   time.Time
}

type roomPlan struct {
	compress bool
	room     ArchiveRoom
	target   domain.BufferID
	read     domain.MessageID
	original int64
	earliest domain.UnixMilli
	latest   domain.UnixMilli
	delayed  map[domain.UnixMilli]bool
	unread   bool
	prior    *importReceipt
	result   roomResult
}

type importReceipt struct {
	skipped domain.Events
	first   domain.MessageID
}

type roomResult struct {
	digest      string
	stats       ImportReport
	slots, read domain.MessageID
}

func (p *ImportPlan) Signature() string { return p.key }

func (p *ImportPlan) Check() error {
	if p.Report.Overlap > 0 && p.options.Overlap == "" {
		return errors.New("this archive overlaps saved history. Review the counts and choose --overlap match or --overlap keep, or import to a separate network")
	}
	if c := p.Report.Total; c.Added == 0 && c.Existing == 0 && c.Skipped == 0 && c.Processed == 0 {
		return errors.New("no supported history to import")
	}
	return nil
}

func PreviewImport(ctx context.Context, path string, archive Archive, src ArchiveSource, options ImportOptions) (*ImportPlan, error) {
	if err := options.validate(); err != nil {
		return nil, err
	}
	if err := archive.validate(); err != nil {
		return nil, err
	}
	p := &ImportPlan{source: src, Network: options.Into, archive: archive, options: options, basePath: path}
	p.cutoff = time.Now().UTC().AddDate(0, 0, -DefaultCompressionDays).Truncate(time.Millisecond)
	p.Report.ByKind = make(map[domain.MessageKind]ImportCounts)
	p.Report.Unassigned = archive.Unassigned
	p.Report.OtherNetworks = archive.OtherNetworks
	if path == "" && options.Compress && options.AnnounceSource == nil {
		p.labels = make(importNames)
	}
	if options.Into == 0 && options.IntoName == "" {
		p.Name = strings.TrimSpace(options.Name)
		if p.Name == "" {
			p.Name = strings.TrimSpace(archive.Name) + " (" + archive.Format + " archive)"
		}
		if len(p.Name) > 255 || strings.ContainsAny(p.Name, "\r\n\x00") {
			return nil, errors.New("choose a shorter archive name without control characters")
		}
	}
	var db *sql.DB
	var ledger bool
	if path != "" {
		if err := existingStore(path); err != nil {
			return nil, err
		}
		if err := registerFunctions(); err != nil {
			return nil, err
		}
		opened, err := openReader(path)
		if err != nil {
			return nil, err
		}
		db = opened
		defer db.Close()
		if err := checkFormat(ctx, db); err != nil {
			return nil, err
		}
		var format int
		if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&format); err != nil {
			return nil, err
		}
		if format != 3 {
			return nil, errors.New("open the data directory once with this version of blabbrr before importing")
		}
		if err := sealedOnly(ctx, db); err != nil {
			return nil, err
		}
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='history_imports' AND type='table')").Scan(&ledger); err != nil {
			return nil, err
		}
		switch {
		case options.IntoName != "":
			err := db.QueryRowContext(ctx, "SELECT id,name FROM networks WHERE name=? COLLATE BINARY", options.IntoName).Scan(&p.Network, &p.Name)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, errors.New("no network with that exact name. Check the spelling or use its ID with --into")
			}
			if err != nil {
				return nil, err
			}
		case p.Network != 0:
			if err := db.QueryRowContext(ctx, "SELECT name FROM networks WHERE id=?", p.Network).Scan(&p.Name); err != nil {
				return nil, fmt.Errorf("select destination network %d: %w", p.Network, err)
			}
		default:
			var id domain.NetworkID
			err := db.QueryRowContext(ctx, "SELECT id FROM networks WHERE name=? COLLATE NOCASE", p.Name).Scan(&id)
			if err == nil {
				return nil, fmt.Errorf("network %d already uses this name. Select it with --into %d or choose a different --name", id, id)
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		if err := checkBackfillFinished(ctx, db, p.Network); err != nil {
			return nil, err
		}
	} else if options.Into != 0 || options.IntoName != "" {
		return nil, errors.New("the data directory has no networks to import into")
	}
	for _, room := range archive.Rooms {
		r := roomPlan{room: room}
		if p.Network != 0 && room.Kind != "" {
			if err := r.lookup(ctx, db, p.Network); err != nil {
				return nil, err
			}
			if r.target != 0 && ledger {
				if err := p.receipt(ctx, db, src, &r); err != nil {
					return nil, err
				}
			}
		}
		r.compress = options.Compress
		if r.compress && options.AnnounceSource != nil {
			r.compress = false
			if p.Network != 0 && room.Kind == domain.BufferChannel {
				var policy RoomRetention
				var address string
				err := db.QueryRowContext(ctx, "SELECT coalesce(b.channel_type,'auto'),coalesce(json_extract(n.config,'$.config.address'),'') FROM networks n LEFT JOIN buffers b ON b.network_id=n.id AND b.id=? WHERE n.id=?", r.target, p.Network).Scan(&policy.Type, &address)
				if err != nil {
					return nil, fmt.Errorf("read archive channel type: %w", err)
				}
				policy.DetectedBy = options.AnnounceSource(address, room.Name)
				r.compress = policy.announce()
			}
		}
		result, err := p.scan(ctx, db, src, r, nil)
		if err != nil {
			return nil, fmt.Errorf("preview conversation %d: %w", room.ID, err)
		}
		r.result = result
		p.Report.include(result.stats)
		p.rooms = append(p.rooms, r)
	}
	p.labels.selectNames()
	key, err := p.jobKey(ctx)
	if err != nil {
		return nil, err
	}
	p.key = key
	return p, nil
}

func (r *roomPlan) lookup(ctx context.Context, db *sql.DB, network domain.NetworkID) error {
	var kind domain.BufferKind
	err := db.QueryRowContext(ctx, "SELECT id,kind,read_upto FROM buffers WHERE network_id=? AND folded=?", network, domain.Fold(r.room.Name)).Scan(&r.target, &kind, &r.read)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read existing conversation: %w", err)
	}
	if kind != r.room.Kind {
		return fmt.Errorf("conversation %d has a different type in blabbrr", r.room.ID)
	}
	rows, err := db.QueryContext(ctx, "SELECT id,ts FROM message_log WHERE buffer_id=? ORDER BY id", r.target)
	if err != nil {
		return err
	}
	defer rows.Close()
	var id domain.MessageID
	var at domain.UnixMilli
	for rows.Next() {
		if err := rows.Scan(&id, &at); err != nil {
			return err
		}
		if r.original == 0 {
			r.earliest, r.latest = at, at
		}
		if at < r.latest && len(r.delayed) < maxDelayedTimes {
			if r.delayed == nil {
				r.delayed = make(map[domain.UnixMilli]bool)
			}
			r.delayed[at] = true
		}
		r.earliest = min(r.earliest, at)
		r.latest = max(r.latest, at)
		r.original++
	}
	r.unread = id > r.read
	return rows.Err()
}

func (p *ImportPlan) receipt(ctx context.Context, db *sql.DB, src ArchiveSource, r *roomPlan) error {
	var prior bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM history_imports WHERE buffer_id=?)", r.target).Scan(&prior); err != nil {
		return err
	}
	if !prior {
		return nil
	}
	sum, err := p.fingerprint(r.room)
	if err != nil {
		return err
	}
	var slots domain.MessageID
	var last domain.UnixMilli
	if err := src.ReadRoom(ctx, r.room, func(line ArchiveLine) error {
		if line.Kind != "" {
			slots++
			last = line.Time
		}
		return sum.add(line)
	}); err != nil {
		return err
	}
	var receipt importReceipt
	err = db.QueryRowContext(ctx, "SELECT skipped,first_id FROM history_imports WHERE buffer_id=? AND digest=?", r.target, sum.value()).Scan(&receipt.skipped, &receipt.first)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if receipt.first > 0 && receipt.skipped&^p.options.Skip != 0 && r.original > 0 {
		var conflict bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM message_log
 WHERE buffer_id=? AND id>=? AND ts<?)`, r.target, receipt.first+slots, last).Scan(&conflict); err != nil {
			return err
		}
		if conflict {
			receipt.first = 0
		}
	}
	r.prior = &receipt
	return nil
}

type importDigest struct {
	h   hash.Hash
	buf []byte
}

func (p *ImportPlan) fingerprint(room ArchiveRoom) (*importDigest, error) {
	digest := &importDigest{h: sha256.New()}
	scope := []any{p.archive.Format, p.archive.Owner, p.archive.Network, room.ID, room.Name, room.Kind}
	if p.archive.UUID != "" {
		scope = append(scope, p.archive.UUID)
	}
	key, err := json.Marshal(scope)
	if err != nil {
		return nil, err
	}
	digest.h.Write(key)
	return digest, nil
}

func (d *importDigest) add(row ArchiveLine) error {
	text, style := row.Text, row.Style
	if row.Origin.Aside != "" {
		label := row.Origin.Aside + ": "
		text = strings.TrimPrefix(text, label)
		if len(style) > 0 && style[0].Text == label {
			style = style[1:]
		}
	}
	b := binary.AppendVarint(d.buf[:0], row.ID)
	b = binary.AppendVarint(b, int64(row.Time))
	b = binary.AppendVarint(b, int64(draftFlags(row.Draft)&^flagAudienceUnknown))
	for _, s := range [...]string{string(row.Kind), row.Nick, text, row.MsgID, string(row.Role), row.Reply.MsgID} {
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	if len(style) != 0 {
		encoded, err := json.Marshal(style)
		if err != nil {
			return err
		}
		b = binary.AppendUvarint(b, uint64(len(encoded)))
		b = append(b, encoded...)
	} else {
		b = append(b, 0)
	}
	d.h.Write(b)
	if row.original != nil {
		d.h.Write(row.original[:])
	}
	d.buf = b[:0]
	return nil
}

func (d *importDigest) value() string { return hex.EncodeToString(d.h.Sum(nil)) }

func (p *ImportPlan) jobKey(ctx context.Context) (string, error) {
	hasher := sha256.New()
	if p.basePath != "" {
		base, err := os.Open(p.basePath)
		if err != nil {
			return "", err
		}
		defer base.Close()
		wal, err := os.Stat(p.basePath + "-wal")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err == nil && wal.Size() > 0 {
			return "", errors.New("stop blabbrr and let it checkpoint the database before importing history")
		}
		buf := make([]byte, 128<<10)
		for {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			n, err := base.Read(buf)
			if n > 0 {
				hasher.Write(buf[:n])
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return "", err
			}
		}
	}
	report := p.Report
	report.Estimate = 0
	if err := json.MarshalWrite(hasher, []any{"archive-v4", p.archive, p.options, p.options.AnnounceSource != nil, DefaultCompressionDays, DefaultRecentMessages, report}, json.Deterministic(true)); err != nil {
		return "", err
	}
	for _, r := range p.rooms {
		hasher.Write([]byte(r.result.digest))
		hasher.Write([]byte{0})
		if r.compress {
			hasher.Write([]byte{1})
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}
