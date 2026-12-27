package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
)

// KeyFileName is the encryption key file that blabbrr keeps beside the
// database unless the owner names another.
const KeyFileName = "blabbrr.key"

// ErrKeyMissing reports a database with encrypted credentials and no key file to read them.
var ErrKeyMissing = errors.New("history: the encryption key file is missing")

var pushPrivateScope = encryption.Scope{Table: "push_keys", Column: "private", Row: "1"}

func pushDeviceScope(endpoint string) encryption.Scope {
	return encryption.Scope{Table: "push_devices", Column: "auth", Row: endpoint}
}

// KeyFile resolves the key file of a database: the configured one, or the
// default beside the database.
func KeyFile(database, configured string) string {
	if configured != "" {
		return configured
	}
	return filepath.Join(filepath.Dir(database), KeyFileName)
}

type executor interface {
	queryer
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type storedNetwork struct {
	Config                 domain.NetworkConfig          `json:"config"`
	Sealed                 map[domain.SecretField]string `json:"sealed,omitempty"`
	ServerPasswordRevision int64                         `json:"login,omitzero"`
	Legacy                 *legacySecrets                `json:"secrets,omitempty"`
}

type legacySecrets struct {
	ServerPassword  string
	AccountPassword string
	InviteCommands  []string
	OnceCommands    []string
	ChannelKeys     map[string]string
}

func (l legacySecrets) into(config *domain.NetworkConfig) {
	config.Secrets.ServerPassword, config.Secrets.AccountPassword = l.ServerPassword, l.AccountPassword
	for channel, key := range l.ChannelKeys {
		config.Secrets.Put(domain.ChannelKeyField(channel), key)
	}
	for _, command := range l.InviteCommands {
		config.AddPrivateInvite(command, false)
	}
	for _, command := range l.OnceCommands {
		config.AddPrivateInvite(command, true)
	}
}

func networkScope(id domain.NetworkID, field domain.SecretField) encryption.Scope {
	return encryption.Scope{Table: "networks", Column: "config.sealed." + string(field), Row: strconv.FormatInt(int64(id), 10)}
}

type keySetup struct {
	file      string
	ring      *encryption.Keyring
	generated bool
}

func prepareDatabase(ctx context.Context, db *sql.DB, database, configured string) (keySetup, error) {
	path := KeyFile(database, configured)
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	ring, err := encryption.LoadKeyForWriting(path, configured != "")
	if err != nil {
		if !errors.Is(err, encryption.ErrKeyFileNotFound) {
			return keySetup{}, err
		}
		if configured != "" {
			return keySetup{}, fmt.Errorf("%w: --encryption-key-file is set but the file does not exist. Only the default key file is generated: %w", ErrKeyMissing, err)
		}
	}
	if err := migrate(ctx, db); err != nil {
		return keySetup{}, err
	}
	setup := keySetup{file: path, ring: ring}
	if ring == nil {
		setup.ring, setup.generated, err = initializeKey(ctx, db, path)
		if err != nil {
			return keySetup{}, err
		}
	}
	if err := sealPlaintext(ctx, db, setup.ring); err != nil {
		return keySetup{}, err
	}
	return setup, nil
}

func initializeKey(ctx context.Context, db queryer, path string) (*encryption.Keyring, bool, error) {
	used, err := keysInUse(ctx, db)
	if err != nil {
		return nil, false, err
	}
	if len(used) > 0 {
		return nil, false, fmt.Errorf("%w: credentials are sealed with key %s and %s is gone. Restore the key file, or point --encryption-key-file at it. If the key is lost, write a new one with blabbrr encryption generate-key --output %s and enter the credentials again",
			ErrKeyMissing, used[0], path, path)
	}
	ring, err := encryption.CreateKeyFile(path)
	if errors.Is(err, fs.ErrExist) {
		ring, err = encryption.LoadKeyForWriting(path, false)
		return ring, false, err
	}
	return ring, err == nil, err
}

func keysInUse(ctx context.Context, db queryer) ([]string, error) {
	sealed, err := sealedValues(ctx, db)
	if err != nil {
		return nil, err
	}
	var used []string
	for _, each := range sealed {
		if id, ok := encryption.SealedKeyID(each.value); ok && !slices.Contains(used, id) {
			used = append(used, id)
		}
	}
	slices.Sort(used)
	return used, nil
}

type sealedValue struct {
	owner string
	scope encryption.Scope
	value string
}

func sealedValues(ctx context.Context, db queryer) ([]sealedValue, error) {
	var values []sealedValue
	networks, err := storedNetworks(ctx, db)
	if err != nil {
		return nil, err
	}
	for _, network := range networks {
		for _, field := range slices.Sorted(maps.Keys(network.stored.Sealed)) {
			values = append(values, sealedValue{
				owner: network.stored.Config.Name + ": " + field.Describe(),
				scope: networkScope(network.id, field),
				value: network.stored.Sealed[field],
			})
		}
	}
	moves, err := storedMoves(ctx, db)
	if err != nil {
		return nil, err
	}
	for _, move := range moves {
		for _, field := range slices.Sorted(maps.Keys(move.stored.Sealed)) {
			values = append(values, sealedValue{
				owner: "the move of " + move.stored.Config.Name + " off soju: " + field.Describe(),
				scope: moveScope(move.network, field),
				value: move.stored.Sealed[field],
			})
		}
	}
	var private string
	err = db.QueryRowContext(ctx, `SELECT private FROM push_keys WHERE id = 1`).Scan(&private)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("read the push keys: %w", err)
	}
	if err == nil {
		values = append(values, sealedValue{owner: "the push signing key", scope: pushPrivateScope, value: private})
	}
	rows, err := db.QueryContext(ctx, `SELECT endpoint, auth FROM push_devices ORDER BY added, endpoint`)
	if err != nil {
		return nil, fmt.Errorf("read the push devices: %w", err)
	}
	devices, err := collect(rows, func(rows *sql.Rows) (sealedValue, error) {
		var endpoint, auth string
		err := rows.Scan(&endpoint, &auth)
		return sealedValue{owner: "a push subscription", scope: pushDeviceScope(endpoint), value: auth}, err
	})
	if err != nil {
		return nil, fmt.Errorf("read the push devices: %w", err)
	}
	values = append(values, devices...)
	uploads, err := storedUploadKeys(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("read upload credentials: %w", err)
	}
	for _, r := range uploads {
		values = append(values, sealedValue{owner: "the API key of upload destination " + r.Name, scope: r.scope(), value: r.sealed})
	}
	return values, nil
}

type moveRow struct {
	network domain.NetworkID
	stored  storedMove
}

func storedMoves(ctx context.Context, db queryer) ([]moveRow, error) {
	var upgraded bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='soju_moves')`).Scan(&upgraded); err != nil {
		return nil, fmt.Errorf("check for moves off soju: %w", err)
	}
	if !upgraded {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT network_id,plan FROM soju_moves WHERE plan!='' ORDER BY network_id`)
	if err != nil {
		return nil, fmt.Errorf("list the moves off soju: %w", err)
	}
	return collect(rows, func(rows *sql.Rows) (moveRow, error) {
		var row moveRow
		var blob string
		if err := rows.Scan(&row.network, &blob); err != nil {
			return row, err
		}
		var err error
		row.stored, err = decodeMove(row.network, blob)
		return row, err
	})
}

type networkRow struct {
	id     domain.NetworkID
	stored storedNetwork
}

func storedNetworks(ctx context.Context, db queryer) ([]networkRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, config FROM networks ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list networks: %w", err)
	}
	return collect(rows, func(rows *sql.Rows) (networkRow, error) {
		var row networkRow
		var blob string
		if err := rows.Scan(&row.id, &blob); err != nil {
			return row, err
		}
		if err := json.Unmarshal([]byte(blob), &row.stored); err != nil {
			return row, fmt.Errorf("decode network %d: %w", row.id, err)
		}
		return row, nil
	})
}

// openNetwork decodes a stored network and decrypts its credentials. A value
// that does not open is listed as unreadable and stays stored.
func openNetwork(keys *encryption.Keyring, id domain.NetworkID, blob string) (domain.NetworkConfig, storedNetwork, error) {
	var stored storedNetwork
	if err := json.Unmarshal([]byte(blob), &stored); err != nil {
		return domain.NetworkConfig{}, stored, fmt.Errorf("decode network %d: %w", id, err)
	}
	config := stored.Config
	if config.LastInviteID == 0 {
		for _, invite := range config.Invites {
			if n, err := strconv.ParseUint(strings.TrimPrefix(invite.ID, "c"), 10, 64); err == nil {
				config.LastInviteID = max(config.LastInviteID, n)
			}
		}
	}
	if stored.Legacy != nil {
		stored.Legacy.into(&config)
	}
	for _, field := range slices.Sorted(maps.Keys(stored.Sealed)) {
		plain, err := "", encryption.ErrUnreadable
		if keys != nil {
			plain, err = keys.Open(networkScope(id, field), stored.Sealed[field])
		}
		if err != nil {
			config.Secrets.Unreadable = append(config.Secrets.Unreadable, field)
			continue
		}
		config.Secrets.Put(field, plain)
	}
	return config, stored, nil
}

// sealNetwork encodes a network for its row. A value that did not change
// keeps the text it was stored with, and an unreadable value stays as it is
// until the owner replaces it.
func sealNetwork(keys *encryption.Keyring, id domain.NetworkID, config domain.NetworkConfig, before *storedNetwork) (string, error) {
	next := storedNetwork{Config: config}
	var old domain.NetworkSecrets
	if before != nil {
		next.ServerPasswordRevision = before.ServerPasswordRevision
		for _, field := range slices.Sorted(maps.Keys(before.Sealed)) {
			plain, err := "", encryption.ErrUnreadable
			if keys != nil {
				plain, err = keys.Open(networkScope(id, field), before.Sealed[field])
			}
			if err != nil {
				old.Unreadable = append(old.Unreadable, field)
				continue
			}
			old.Put(field, plain)
		}
		if before.Legacy != nil {
			legacy := domain.NetworkConfig{}
			before.Legacy.into(&legacy)
			old = legacy.Secrets
		}
	}
	fields, known := config.Secrets.Fields(), old.Fields()
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		if before != nil && known[field] == fields[field] && before.Sealed[field] != "" {
			put(&next, field, before.Sealed[field])
			continue
		}
		if keys == nil {
			return "", fmt.Errorf("save network %q: no encryption key is loaded for its credentials", config.Name)
		}
		sealed, err := keys.Seal(networkScope(id, field), fields[field])
		if err != nil {
			return "", fmt.Errorf("could not encrypt %s of network %q: %w", field.Describe(), config.Name, err)
		}
		put(&next, field, sealed)
	}
	for _, field := range config.Secrets.Unreadable {
		if _, replaced := fields[field]; !replaced && before != nil && before.Sealed[field] != "" {
			put(&next, field, before.Sealed[field])
		}
	}
	if before != nil {
		const field = domain.SecretServerPassword
		changed := next.Sealed[field] != before.Sealed[field]
		if before.Legacy != nil {
			changed = known[field] != fields[field]
		}
		if changed {
			next.ServerPasswordRevision++
		}
	}
	blob, err := json.Marshal(next)
	if err != nil {
		return "", fmt.Errorf("encode network %q: %w", config.Name, err)
	}
	return string(blob), nil
}

func put(stored *storedNetwork, field domain.SecretField, sealed string) {
	if stored.Sealed == nil {
		stored.Sealed = make(map[domain.SecretField]string)
	}
	stored.Sealed[field] = sealed
}

// writeNetwork inserts a network when id is 0 and updates it otherwise,
// inside the caller's transaction. A new row gets its ID before its
// credentials are sealed, because each value is bound to that ID.
func writeNetwork(ctx context.Context, tx executor, keys *encryption.Keyring, id domain.NetworkID, config domain.NetworkConfig, confirmed AutobrrRevision) (domain.Network, error) {
	saved := domain.Network{Config: config}
	var before *storedNetwork
	var access AutobrrRevocationError
	if id == 0 {
		err := tx.QueryRowContext(ctx,
			`INSERT INTO networks (name, config, position) VALUES (?, '{}', (SELECT coalesce(max(position), 0) + 1 FROM networks)) RETURNING id`,
			config.Name).Scan(&id)
		if err != nil {
			return saved, fmt.Errorf("add network %q: %w", config.Name, err)
		}
	} else {
		var blob string
		err := tx.QueryRowContext(ctx, `SELECT n.config, n.name, coalesce(g.revision, '')
 FROM networks n LEFT JOIN autobrr_grants g ON g.network_id=n.id WHERE n.id=?`, id).Scan(&blob, &access.Network, &access.Revision)
		if errors.Is(err, sql.ErrNoRows) {
			return saved, ErrNotFound
		}
		if err != nil {
			return saved, fmt.Errorf("read network %q: %w", config.Name, err)
		}
		before = new(storedNetwork)
		if err := json.Unmarshal([]byte(blob), before); err != nil {
			return saved, fmt.Errorf("decode network %d: %w", id, err)
		}
	}
	blob, err := sealNetwork(keys, id, config, before)
	if err != nil {
		return saved, err
	}
	err = tx.QueryRowContext(ctx, `UPDATE networks SET name = ?, config = ? WHERE id = ? RETURNING id, muted, position`,
		config.Name, blob, id).Scan(&saved.ID, &saved.Muted, &saved.Position)
	if err != nil {
		return saved, fmt.Errorf("save network %q: %w", config.Name, err)
	}
	if err := access.check(ctx, tx, id, confirmed); err != nil {
		return domain.Network{}, err
	}
	return saved, nil
}

const pendingCredentialCheckpoint = "pending-credential-checkpoint"

func sealPlaintext(ctx context.Context, db *sql.DB, keys *encryption.Keyring) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("open the database to encrypt saved credentials: %w", err)
	}
	defer conn.Close()
	pending, err := plaintextLeft(ctx, conn)
	if err != nil || !pending {
		return err
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA secure_delete = ON"); err != nil {
		return fmt.Errorf("prepare to overwrite saved credentials: %w", err)
	}
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA secure_delete = OFF") }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin encrypting saved credentials: %w", err)
	}
	defer rollback(tx)
	networks, err := storedNetworks(ctx, tx)
	if err != nil {
		return err
	}
	for _, network := range networks {
		if network.stored.Legacy == nil {
			continue
		}
		config := network.stored.Config
		network.stored.Legacy.into(&config)
		blob, err := sealNetwork(keys, network.id, config, &network.stored)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE networks SET config = ? WHERE id = ?`, blob, network.id); err != nil {
			return fmt.Errorf("encrypt the credentials of network %d: %w", network.id, err)
		}
	}
	var private string
	err = tx.QueryRowContext(ctx, `SELECT private FROM push_keys WHERE id = 1`).Scan(&private)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read the push keys: %w", err)
	}
	if _, sealed := encryption.SealedKeyID(private); err == nil && !sealed {
		value, err := keys.Seal(pushPrivateScope, private)
		if err != nil {
			return fmt.Errorf("encrypt the push signing key: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE push_keys SET private = ? WHERE id = 1`, value); err != nil {
			return fmt.Errorf("encrypt the push signing key: %w", err)
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT endpoint, auth FROM push_devices`)
	if err != nil {
		return fmt.Errorf("read the push devices: %w", err)
	}
	devices, err := collect(rows, func(rows *sql.Rows) (domain.PushDevice, error) {
		var device domain.PushDevice
		err := rows.Scan(&device.Endpoint, &device.Auth)
		return device, err
	})
	if err != nil {
		return fmt.Errorf("read the push devices: %w", err)
	}
	for _, device := range devices {
		if _, sealed := encryption.SealedKeyID(device.Auth); sealed {
			continue
		}
		value, err := keys.Seal(pushDeviceScope(device.Endpoint), device.Auth)
		if err != nil {
			return fmt.Errorf("encrypt a push subscription: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE push_devices SET auth = ? WHERE endpoint = ?`, value, device.Endpoint); err != nil {
			return fmt.Errorf("encrypt a push subscription: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO migrations(script) VALUES(?)", pendingCredentialCheckpoint); err != nil {
		return fmt.Errorf("record the pending journal cleanup: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit the encrypted credentials: %w", err)
	}
	if err := truncateJournal(ctx, conn); err != nil {
		return fmt.Errorf("clear the journal after encrypting saved credentials: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "DELETE FROM migrations WHERE script=?", pendingCredentialCheckpoint); err != nil {
		return fmt.Errorf("finish clearing the previous credentials: %w", err)
	}
	return nil
}

func plaintextLeft(ctx context.Context, db queryer) (bool, error) {
	var pending bool
	err := db.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM networks WHERE json_type(config, '$.secrets') IS NOT NULL)
 OR EXISTS(SELECT 1 FROM push_keys WHERE private != '' AND private NOT LIKE ?)
 OR EXISTS(SELECT 1 FROM push_devices WHERE auth != '' AND auth NOT LIKE ?)
 OR EXISTS(SELECT 1 FROM migrations WHERE script=?)`, encryption.Prefix+"%", encryption.Prefix+"%", pendingCredentialCheckpoint).Scan(&pending)
	if err != nil {
		return false, fmt.Errorf("look for credentials saved by an earlier version: %w", err)
	}
	return pending, nil
}

// KeyUse says how many saved values one key encrypts, and whether the key file holds that key.
type KeyUse struct {
	Key    string
	Values int
	Held   bool
}

// KeyReport describes the encrypted values of a database against a key file.
type KeyReport struct {
	// Current is the id of the key that seals new values.
	Current string
	Keys    []KeyUse
	// Unreadable names each saved value that no key in the file opens.
	Unreadable []string
	// Resealed counts the values moved to the current key.
	Resealed int
	// Unused lists the older keys in the file that no saved value needs.
	Unused []string
	// Generated says that this start wrote the key file.
	Generated bool
}

// Missing lists the keys that saved values need and the key file lacks.
func (r KeyReport) Missing() []string {
	var missing []string
	for _, use := range r.Keys {
		if !use.Held {
			missing = append(missing, use.Key)
		}
	}
	return missing
}

// CheckKeys opens every encrypted value of a stopped server's database and
// reports the keys in use.
func CheckKeys(ctx context.Context, database, keyFile string) (report KeyReport, err error) {
	err = withExclusiveStore(ctx, database, func(db *sql.DB) error {
		ring, err := encryption.LoadKeyFile(KeyFile(database, keyFile))
		if err != nil {
			return err
		}
		if err := sealedOnly(ctx, db); err != nil {
			return err
		}
		report, err = inspectKeys(ctx, db, ring)
		return err
	})
	return report, err
}

// RotateKeys adds a new key at the top of the key file and seals every
// readable value of a stopped server's database with it. The old keys stay
// in the file for the backups they still open. Only one rotation runs at a
// time. A rotation that stops after writing the key file loses nothing: the
// file holds every key, and the next start seals the rest.
func RotateKeys(ctx context.Context, database, keyFile string) (report KeyReport, err error) {
	path := KeyFile(database, keyFile)
	unlock, err := encryption.LockKeyFile(path)
	if err != nil {
		return report, err
	}
	defer unlock()
	err = withExclusiveStore(ctx, database, func(db *sql.DB) error {
		ring, err := encryption.LoadKeyFile(path)
		if err != nil {
			return err
		}
		if err := sealedOnly(ctx, db); err != nil {
			return err
		}
		current, err := inspectKeys(ctx, db, ring)
		if err != nil {
			return err
		}
		if len(current.Unreadable) != 0 {
			return errors.New("cannot rotate with unreadable credentials. The key file is unchanged. Run encryption check and restore any missing keys first")
		}
		next, err := ring.WithNewKey()
		if err != nil {
			return err
		}
		if err := encryption.WriteKeyFile(path, next); err != nil {
			return err
		}
		report, err = reseal(ctx, db, next)
		if err != nil {
			return fmt.Errorf("could not re-encrypt credentials. The key file holds the new key and the old ones. Run rotate-key again, or start blabbrr, to finish: %w", err)
		}
		if len(report.Unreadable) != 0 {
			return errors.New("rotation left unreadable credentials. Keep all keys and run encryption check")
		}
		return nil
	})
	return report, err
}

func sealedOnly(ctx context.Context, db queryer) error {
	pending, err := plaintextLeft(ctx, db)
	if err != nil {
		return err
	}
	if pending {
		return errors.New("this database still holds credentials from an earlier version. Start blabbrr once to encrypt them")
	}
	return nil
}

// reseal moves the values under an older key to the current one, in one
// transaction, and reports what the database holds afterwards.
func reseal(ctx context.Context, db *sql.DB, ring *encryption.Keyring) (KeyReport, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return KeyReport{}, fmt.Errorf("begin re-encrypting credentials: %w", err)
	}
	defer rollback(tx)
	resealed, err := resealAll(ctx, tx, ring)
	if err != nil {
		return KeyReport{}, err
	}
	report, err := inspectKeys(ctx, tx, ring)
	if err != nil {
		return KeyReport{}, err
	}
	report.Resealed = resealed
	if err := tx.Commit(); err != nil {
		return KeyReport{}, fmt.Errorf("commit the re-encrypted credentials: %w", err)
	}
	return report, nil
}

func inspectKeys(ctx context.Context, db queryer, ring *encryption.Keyring) (KeyReport, error) {
	report := KeyReport{Current: ring.CurrentKeyID()}
	values, err := sealedValues(ctx, db)
	if err != nil {
		return report, err
	}
	uses := map[string]int{}
	for _, each := range values {
		if each.value == "" {
			continue
		}
		if id, ok := encryption.SealedKeyID(each.value); ok {
			uses[id]++
		}
		if _, err := ring.Open(each.scope, each.value); err != nil {
			report.Unreadable = append(report.Unreadable, each.owner)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(uses)) {
		report.Keys = append(report.Keys, KeyUse{Key: id, Values: uses[id], Held: ring.Has(id)})
	}
	for _, id := range ring.KeyIDs()[1:] {
		if uses[id] == 0 {
			report.Unused = append(report.Unused, id)
		}
	}
	return report, nil
}

func resealAll(ctx context.Context, tx *sql.Tx, keys *encryption.Keyring) (int, error) {
	changed := 0
	fresh := func(scope encryption.Scope, sealed string) (string, error) {
		if id, _ := encryption.SealedKeyID(sealed); sealed == "" || id == keys.CurrentKeyID() {
			return sealed, nil
		}
		plain, err := keys.Open(scope, sealed)
		if errors.Is(err, encryption.ErrUnreadable) {
			return sealed, nil
		}
		if err != nil {
			return "", err
		}
		next, err := keys.Seal(scope, plain)
		if err != nil {
			return "", err
		}
		changed++
		return next, nil
	}
	networks, err := storedNetworks(ctx, tx)
	if err != nil {
		return 0, err
	}
	for _, network := range networks {
		moved := false
		for field, sealed := range network.stored.Sealed {
			next, err := fresh(networkScope(network.id, field), sealed)
			if err != nil {
				return 0, fmt.Errorf("re-encrypt network %d: %w", network.id, err)
			}
			network.stored.Sealed[field] = next
			moved = moved || next != sealed
		}
		if !moved {
			continue
		}
		blob, err := json.Marshal(network.stored)
		if err != nil {
			return 0, fmt.Errorf("encode network %d: %w", network.id, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE networks SET config = ? WHERE id = ?`, string(blob), network.id); err != nil {
			return 0, fmt.Errorf("encrypt the credentials of network %d again: %w", network.id, err)
		}
	}
	moves, err := storedMoves(ctx, tx)
	if err != nil {
		return 0, err
	}
	for _, move := range moves {
		before := changed
		for field, sealed := range move.stored.Sealed {
			if move.stored.Sealed[field], err = fresh(moveScope(move.network, field), sealed); err != nil {
				return 0, fmt.Errorf("re-encrypt the move of network %d: %w", move.network, err)
			}
		}
		if changed == before {
			continue
		}
		plan, err := encodeMove(move.network, move.stored)
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE soju_moves SET plan=? WHERE network_id=?`, plan, move.network); err != nil {
			return 0, fmt.Errorf("encrypt the move of network %d again: %w", move.network, err)
		}
	}
	var private string
	err = tx.QueryRowContext(ctx, `SELECT private FROM push_keys WHERE id = 1`).Scan(&private)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("read the push keys: %w", err)
	}
	if next, err := fresh(pushPrivateScope, private); err != nil {
		return 0, fmt.Errorf("re-encrypt push signing key: %w", err)
	} else if next != private {
		if _, err := tx.ExecContext(ctx, `UPDATE push_keys SET private = ? WHERE id = 1`, next); err != nil {
			return 0, fmt.Errorf("encrypt the push signing key again: %w", err)
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT endpoint, auth FROM push_devices`)
	if err != nil {
		return 0, fmt.Errorf("read the push devices: %w", err)
	}
	devices, err := collect(rows, func(rows *sql.Rows) (domain.PushDevice, error) {
		var device domain.PushDevice
		err := rows.Scan(&device.Endpoint, &device.Auth)
		return device, err
	})
	if err != nil {
		return 0, fmt.Errorf("read the push devices: %w", err)
	}
	for _, device := range devices {
		next, err := fresh(pushDeviceScope(device.Endpoint), device.Auth)
		if err != nil {
			return 0, fmt.Errorf("re-encrypt push subscription: %w", err)
		}
		if next == device.Auth {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE push_devices SET auth = ? WHERE endpoint = ?`, next, device.Endpoint); err != nil {
			return 0, fmt.Errorf("encrypt a push subscription again: %w", err)
		}
	}
	uploads, err := storedUploadKeys(ctx, tx)
	if err != nil {
		return 0, fmt.Errorf("read upload credentials: %w", err)
	}
	for _, r := range uploads {
		next, err := fresh(r.scope(), r.sealed)
		if err != nil {
			return 0, fmt.Errorf("re-encrypt upload credential: %w", err)
		}
		if next != r.sealed {
			if _, err := tx.ExecContext(ctx, "UPDATE upload_destinations SET api_key=? WHERE id=?", next, r.Version.ID); err != nil {
				return 0, fmt.Errorf("save re-encrypted upload credential: %w", err)
			}
		}
	}
	return changed, nil
}
