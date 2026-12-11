package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (s *Store) SiteIcons(ctx context.Context) ([]domain.SiteIcon, error) {
	rows, err := s.writer.QueryContext(ctx, `SELECT site, hash, tone, fetched_at, failures, retry_at FROM site_icons ORDER BY site`)
	if err != nil {
		return nil, fmt.Errorf("load the site icons: %w", err)
	}
	return collect(rows, func(rows *sql.Rows) (domain.SiteIcon, error) {
		var icon domain.SiteIcon
		err := rows.Scan(&icon.Site, &icon.Hash, &icon.Tone, &icon.FetchedAt, &icon.Failures, &icon.RetryAt)
		return icon, err
	})
}

func (s *Store) SaveSiteIcon(ctx context.Context, icon domain.SiteIcon, png []byte) error {
	_, err := s.writer.ExecContext(ctx,
		`INSERT INTO site_icons (site, png, hash, tone, fetched_at, failures, retry_at) VALUES (?, ?, ?, ?, ?, 0, 0)
		 ON CONFLICT (site) DO UPDATE SET png = excluded.png, hash = excluded.hash, tone = excluded.tone,
		   fetched_at = excluded.fetched_at, failures = 0, retry_at = 0`,
		icon.Site, png, icon.Hash, icon.Tone, icon.FetchedAt)
	if err != nil {
		return fmt.Errorf("save the icon of %s: %w", icon.Site, err)
	}
	return nil
}

func (s *Store) SaveSiteIconFailure(ctx context.Context, site string, failures int, retryAt domain.UnixMilli) error {
	_, err := s.writer.ExecContext(ctx,
		`INSERT INTO site_icons (site, failures, retry_at) VALUES (?, ?, ?)
		 ON CONFLICT (site) DO UPDATE SET failures = excluded.failures, retry_at = excluded.retry_at`,
		site, failures, retryAt)
	if err != nil {
		return fmt.Errorf("save the failed icon fetch of %s: %w", site, err)
	}
	return nil
}

func (r *Reader) SiteIconImage(ctx context.Context, site string) ([]byte, string, error) {
	var png []byte
	var hash string
	err := r.db.QueryRowContext(ctx, `SELECT png, hash FROM site_icons WHERE site = ? AND png IS NOT NULL`, site).Scan(&png, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("read the icon of %s: %w", site, err)
	}
	return png, hash, nil
}
