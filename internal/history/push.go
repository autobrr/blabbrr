package history

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (s *Store) KeepPushKeys(ctx context.Context, candidate domain.PushKeys) (domain.PushKeys, error) {
	sealed, err := s.keys.Seal(pushPrivateScope, candidate.Private)
	if err != nil {
		return domain.PushKeys{}, fmt.Errorf("encrypt the push signing key: %w", err)
	}
	_, err = s.writer.ExecContext(ctx,
		`INSERT OR IGNORE INTO push_keys (id, private, public) VALUES (1, ?, ?)`, sealed, candidate.Public)
	if err != nil {
		return domain.PushKeys{}, fmt.Errorf("store the push keys: %w", err)
	}
	var kept domain.PushKeys
	err = s.writer.QueryRowContext(ctx, `SELECT private, public FROM push_keys WHERE id = 1`).Scan(&kept.Private, &kept.Public)
	if err != nil {
		return domain.PushKeys{}, fmt.Errorf("load the push keys: %w", err)
	}
	if kept.Private, err = s.keys.Open(pushPrivateScope, kept.Private); err != nil {
		return domain.PushKeys{Public: kept.Public}, fmt.Errorf("read the push signing key: %w: %w", domain.ErrSecretUnreadable, err)
	}
	return kept, nil
}

func (s *Store) PushDevices(ctx context.Context) ([]domain.PushDevice, error) {
	rows, err := s.writer.QueryContext(ctx, `SELECT endpoint, p256dh, auth, sign_in_id FROM push_devices ORDER BY added, endpoint`)
	if err != nil {
		return nil, fmt.Errorf("list the push devices: %w", err)
	}
	devices, err := collect(rows, func(rows *sql.Rows) (domain.PushDevice, error) {
		var device domain.PushDevice
		err := rows.Scan(&device.Endpoint, &device.P256dh, &device.Auth, &device.SessionID)
		return device, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the push devices: %w", err)
	}
	readable := devices[:0]
	for _, device := range devices {
		if device.Auth, err = s.keys.Open(pushDeviceScope(device.Endpoint), device.Auth); err == nil {
			readable = append(readable, device)
		}
	}
	return readable, nil
}

func (s *Store) SavePushDevice(ctx context.Context, device domain.PushDevice, added domain.UnixMilli, keep int) error {
	auth, err := s.keys.Seal(pushDeviceScope(device.Endpoint), device.Auth)
	if err != nil {
		return fmt.Errorf("encrypt a push device: %w", err)
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin saving a push device: %w", err)
	}
	defer rollback(tx)
	result, err := tx.ExecContext(ctx,
		`INSERT INTO push_devices (endpoint, p256dh, auth, added, sign_in_id)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (endpoint) DO UPDATE SET p256dh = excluded.p256dh, auth = excluded.auth, added = excluded.added, sign_in_id = excluded.sign_in_id`,
		device.Endpoint, device.P256dh, auth, added, device.SessionID)
	if err != nil {
		return fmt.Errorf("save a push device: %w", err)
	}
	if saved, err := changedOne(result, "save a push device"); err != nil {
		return err
	} else if !saved {
		return ErrNotFound
	}
	if err := trimPushDevices(ctx, tx, keep); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit a push device: %w", err)
	}
	return nil
}

// TrimPushDevices drops the oldest devices beyond keep.
func (s *Store) TrimPushDevices(ctx context.Context, keep int) error {
	return trimPushDevices(ctx, s.writer, keep)
}

func trimPushDevices(ctx context.Context, db executor, keep int) error {
	if keep <= 0 {
		return nil
	}
	_, err := db.ExecContext(ctx,
		`DELETE FROM push_devices WHERE endpoint NOT IN (SELECT endpoint FROM push_devices ORDER BY sign_in_id != '' DESC, added DESC, endpoint LIMIT ?)`, keep)
	if err != nil {
		return fmt.Errorf("drop the oldest push devices: %w", err)
	}
	return nil
}

func (s *Store) DropPushDevice(ctx context.Context, endpoint, sessionID string) error {
	if _, err := s.writer.ExecContext(ctx, `DELETE FROM push_devices WHERE endpoint = ? AND sign_in_id = ?`, endpoint, sessionID); err != nil {
		return fmt.Errorf("drop a push device: %w", err)
	}
	return nil
}

func (s *Store) RenewPushSession(ctx context.Context, previous, current string) error {
	_, err := s.writer.ExecContext(ctx, `UPDATE push_devices SET sign_in_id = ? WHERE sign_in_id = ?`, current, previous)
	return err
}

// DropSessionPushDevices forgets the devices bound to a session that ended.
func (s *Store) DropSessionPushDevices(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	if _, err := s.writer.ExecContext(ctx, `DELETE FROM push_devices WHERE sign_in_id = ?`, sessionID); err != nil {
		return fmt.Errorf("drop the push devices of a session: %w", err)
	}
	return nil
}
