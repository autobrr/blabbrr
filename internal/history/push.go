package history

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (s *Store) KeepPushKeys(ctx context.Context, candidate domain.PushKeys) (domain.PushKeys, error) {
	_, err := s.writer.ExecContext(ctx,
		`INSERT OR IGNORE INTO push_keys (id, private, public) VALUES (1, ?, ?)`, candidate.Private, candidate.Public)
	if err != nil {
		return domain.PushKeys{}, fmt.Errorf("store the push keys: %w", err)
	}
	var kept domain.PushKeys
	err = s.writer.QueryRowContext(ctx, `SELECT private, public FROM push_keys WHERE id = 1`).Scan(&kept.Private, &kept.Public)
	if err != nil {
		return domain.PushKeys{}, fmt.Errorf("load the push keys: %w", err)
	}
	return kept, nil
}

func (s *Store) PushDevices(ctx context.Context) ([]domain.PushDevice, error) {
	rows, err := s.writer.QueryContext(ctx, `SELECT endpoint, p256dh, auth FROM push_devices ORDER BY added, endpoint`)
	if err != nil {
		return nil, fmt.Errorf("list the push devices: %w", err)
	}
	return collect(rows, func(rows *sql.Rows) (domain.PushDevice, error) {
		var device domain.PushDevice
		err := rows.Scan(&device.Endpoint, &device.P256dh, &device.Auth)
		return device, err
	})
}

func (s *Store) SavePushDevice(ctx context.Context, device domain.PushDevice, added domain.UnixMilli, keep int) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin saving a push device: %w", err)
	}
	defer rollback(tx)
	_, err = tx.ExecContext(ctx,
		`INSERT INTO push_devices (endpoint, p256dh, auth, added) VALUES (?, ?, ?, ?)
		 ON CONFLICT (endpoint) DO UPDATE SET p256dh = excluded.p256dh, auth = excluded.auth, added = excluded.added`,
		device.Endpoint, device.P256dh, device.Auth, added)
	if err != nil {
		return fmt.Errorf("save a push device: %w", err)
	}
	_, err = tx.ExecContext(ctx,
		`DELETE FROM push_devices WHERE endpoint NOT IN (SELECT endpoint FROM push_devices ORDER BY added DESC, endpoint LIMIT ?)`, keep)
	if err != nil {
		return fmt.Errorf("drop the oldest push devices: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit a push device: %w", err)
	}
	return nil
}

func (s *Store) DropPushDevice(ctx context.Context, endpoint string) error {
	if _, err := s.writer.ExecContext(ctx, `DELETE FROM push_devices WHERE endpoint = ?`, endpoint); err != nil {
		return fmt.Errorf("drop a push device: %w", err)
	}
	return nil
}
