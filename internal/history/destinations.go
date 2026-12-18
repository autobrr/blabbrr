package history

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"mime"
	"net/url"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/encryption"
)

type UploadEndpoint struct {
	Service, UploadBase, ReadBase string
	Bucket, Region, Addressing    string
}

type UploadVersion struct {
	ID            string `json:"id"`
	Configuration string `json:"configuration"`
	Credential    string `json:"credential"`
}

type UploadDestination struct {
	Version    UploadVersion
	Name       string
	Endpoint   UploadEndpoint
	Credential domain.SecretState
	Allowed    bool
}

type PreparedUpload struct {
	Size      int64
	MediaType string
	Name      string
}

type UploadGrant struct {
	Endpoint UploadEndpoint
	S3       *S3Credentials `json:"-"`
	APIKey   string         `json:"-"`
	Token    string         `json:"-"`
}

type UploadPolicy map[string]UploadLimits

var gofile = UploadEndpoint{Service: "gofile", UploadBase: "https://upload.gofile.io/", ReadBase: "https://gofile.io/d/"}

var uploadServices = map[string]struct {
	defaultReadOrigin bool
	grant             func(UploadEndpoint, string, PreparedUpload) (UploadGrant, error)
}{
	"chibisafe": {grant: func(e UploadEndpoint, key string, _ PreparedUpload) (UploadGrant, error) {
		return UploadGrant{Endpoint: e, APIKey: key}, nil
	}},
	"s3": {grant: authorizeS3},
	"gofile": {grant: func(e UploadEndpoint, token string, _ PreparedUpload) (UploadGrant, error) {
		if e != gofile {
			return UploadGrant{}, ErrUploadRefused
		}
		return UploadGrant{Endpoint: e, Token: token}, nil
	}},
	"zipline": {defaultReadOrigin: true, grant: func(e UploadEndpoint, token string, _ PreparedUpload) (UploadGrant, error) {
		return UploadGrant{Endpoint: e, Token: token}, nil
	}},
}

func SupportedUploads() UploadPolicy {
	policy := make(UploadPolicy, len(uploadServices))
	for id := range uploadServices {
		policy[id] = UploadLimits{}
	}
	return policy
}

func (e UploadEndpoint) DefaultReadBase() string {
	if !uploadServices[e.Service].defaultReadOrigin {
		return ""
	}
	u, err := url.Parse(e.UploadBase)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/"
}

type UploadLimits struct {
	MaxBytes   int64
	MediaTypes []string
}

type UploadDestinations struct {
	store        *Store
	checkSession func(context.Context, string) (bool, error)
	policy       UploadPolicy
}

var ErrUploadRefused = errors.New("upload destination unavailable or changed")

// UploadDestinations serves the account's upload destinations to the sessions
// that checkSession admits.
func (s *Store) UploadDestinations(checkSession func(context.Context, string) (bool, error), policy UploadPolicy) *UploadDestinations {
	rules := make(UploadPolicy, len(policy))
	for service, rule := range policy {
		rule.MediaTypes = slices.Clone(rule.MediaTypes)
		rules[service] = rule
	}
	return &UploadDestinations{store: s, checkSession: checkSession, policy: rules}
}

func (d *UploadDestinations) begin(ctx context.Context, db *sql.DB, session string) (*sql.Tx, error) {
	if session == "" || d.checkSession == nil {
		return nil, ErrUploadRefused
	}
	allowed, err := d.checkSession(ctx, session)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrUploadRefused
	}
	return db.BeginTx(ctx, nil)
}

type uploadRow struct {
	UploadDestination
	endpointJSON string
	sealed       string
}

func (r uploadRow) scope() encryption.Scope {
	v := r.Version
	return encryption.Scope{Table: "upload_destinations", Column: "api_key", Row: v.ID + "|" + v.Configuration + "|" + v.Credential + "|" + r.endpointJSON}
}

const selectUploads = `SELECT id, name, endpoint, configuration_revision, credential_revision, api_key FROM upload_destinations`

func scanUpload(row interface{ Scan(...any) error }) (uploadRow, error) {
	var r uploadRow
	v := &r.Version
	if err := row.Scan(&v.ID, &r.Name, &r.endpointJSON, &v.Configuration, &v.Credential, &r.sealed); err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(r.endpointJSON), &r.Endpoint); err != nil {
		r.Endpoint = UploadEndpoint{}
	}
	return r, nil
}

func (d *UploadDestinations) status(r uploadRow) UploadDestination {
	_, r.Allowed = d.policy[r.Endpoint.Service]
	r.Credential = domain.SecretNone
	if r.sealed != "" {
		r.Credential = domain.SecretSaved
		key, err := d.store.keys.Open(r.scope(), r.sealed)
		if err == nil && r.Endpoint.Service == "s3" {
			_, err = decodeS3(key)
		}
		if err != nil {
			r.Credential = domain.SecretUnreadable
		}
	}
	return r.UploadDestination
}

type UploadCollection struct {
	Default      string
	Destinations []UploadDestination
}

func (d *UploadDestinations) List(ctx context.Context, session string) (UploadCollection, error) {
	tx, err := d.begin(ctx, d.store.reader, session)
	if err != nil {
		return UploadCollection{}, err
	}
	defer rollback(tx)
	var list UploadCollection
	err = tx.QueryRowContext(ctx, "SELECT destination FROM upload_default WHERE id=1").Scan(&list.Default)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return UploadCollection{}, err
	}
	rows, err := tx.QueryContext(ctx, selectUploads+" ORDER BY rowid")
	if err != nil {
		return UploadCollection{}, err
	}
	list.Destinations, err = collect(rows, func(rows *sql.Rows) (UploadDestination, error) {
		r, err := scanUpload(rows)
		if err != nil {
			return UploadDestination{}, err
		}
		return d.status(r), nil
	})
	return list, err
}

const BuiltIn = "built-in"

func (d *UploadDestinations) SetDefault(ctx context.Context, session string, v UploadVersion) error {
	tx, err := d.begin(ctx, d.store.writer, session)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if v.ID != BuiltIn {
		r, err := currentUpload(ctx, tx, v)
		if err != nil {
			return err
		}
		destination := d.status(r)
		keyless := destination.Endpoint == gofile && destination.Credential == domain.SecretNone
		if !destination.Allowed || (!keyless && destination.Credential != domain.SecretSaved) {
			return ErrUploadRefused
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO upload_default(id,destination) VALUES(1,?)
 ON CONFLICT(id) DO UPDATE SET destination=excluded.destination`, v.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func validUploadBase(base string) bool {
	u, err := url.Parse(base)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(base, "?#\\")
}

func (d *UploadDestinations) encodeEndpoint(endpoint UploadEndpoint) (string, error) {
	if _, ok := d.policy[endpoint.Service]; !ok || !validUploadBase(endpoint.UploadBase) || !validUploadBase(endpoint.ReadBase) {
		return "", ErrUploadRefused
	}
	if endpoint.Service == "s3" && !endpoint.validS3() {
		return "", ErrUploadRefused
	}
	blob, err := json.Marshal(endpoint)
	return string(blob), err
}

func (d *UploadDestinations) Add(ctx context.Context, session, name string, endpoint UploadEndpoint, apiKey string) (UploadDestination, error) {
	tx, err := d.begin(ctx, d.store.writer, session)
	if err != nil {
		return UploadDestination{}, err
	}
	defer rollback(tx)
	if strings.TrimSpace(name) == "" {
		return UploadDestination{}, ErrUploadRefused
	}
	blob, err := d.encodeEndpoint(endpoint)
	if err != nil {
		return UploadDestination{}, err
	}
	if endpoint.Service == "gofile" {
		if endpoint != gofile || apiKey != "" {
			return UploadDestination{}, ErrUploadRefused
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM upload_destinations WHERE endpoint=?)", blob).Scan(&exists); err != nil {
			return UploadDestination{}, err
		}
		if exists {
			return UploadDestination{}, ErrUploadRefused
		}
	}
	v := UploadVersion{ID: rand.Text(), Configuration: rand.Text(), Credential: rand.Text()}
	r := uploadRow{Version: v, Name: name, Endpoint: endpoint, endpointJSON: blob}
	r.sealed, err = d.store.keys.Seal(r.scope(), apiKey)
	if err != nil {
		return UploadDestination{}, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO upload_destinations(id,name,endpoint,configuration_revision,credential_revision,api_key) VALUES (?,?,?,?,?,?)", v.ID, name, r.endpointJSON, v.Configuration, v.Credential, r.sealed)
	if err != nil {
		return UploadDestination{}, err
	}
	if err := tx.Commit(); err != nil {
		return UploadDestination{}, err
	}
	return d.status(r), nil
}

func currentUpload(ctx context.Context, tx *sql.Tx, v UploadVersion) (uploadRow, error) {
	r, err := scanUpload(tx.QueryRowContext(ctx, selectUploads+" WHERE id=?", v.ID))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && r.Version != v) {
		return uploadRow{}, ErrUploadRefused
	}
	return r, err
}

func (limits UploadLimits) accepts(file PreparedUpload) bool {
	if file.Size <= 0 || (limits.MaxBytes != 0 && file.Size > limits.MaxBytes) {
		return false
	}
	kind, params, err := mime.ParseMediaType(file.MediaType)
	if err != nil || len(params) != 0 || !strings.EqualFold(kind, file.MediaType) || !strings.Contains(kind, "/") || strings.Contains(kind, "*") {
		return false
	}
	return len(limits.MediaTypes) == 0 || slices.ContainsFunc(limits.MediaTypes, func(allowed string) bool { return strings.EqualFold(allowed, kind) })
}

func (d *UploadDestinations) Grant(ctx context.Context, session string, v UploadVersion, file PreparedUpload) (UploadGrant, error) {
	tx, err := d.begin(ctx, d.store.writer, session)
	if err != nil {
		return UploadGrant{}, err
	}
	defer rollback(tx)
	r, err := currentUpload(ctx, tx, v)
	if err != nil {
		return UploadGrant{}, err
	}
	rule, ok := d.policy[r.Endpoint.Service]
	service := uploadServices[r.Endpoint.Service]
	if !ok || service.grant == nil || !rule.accepts(file) {
		return UploadGrant{}, ErrUploadRefused
	}
	key, err := d.store.keys.Open(r.scope(), r.sealed)
	if err != nil || (key == "" && r.Endpoint != gofile) {
		return UploadGrant{}, ErrUploadRefused
	}
	if err := tx.Commit(); err != nil {
		return UploadGrant{}, err
	}
	return service.grant(r.Endpoint, key, file)
}

func storedUploadKeys(ctx context.Context, db queryer) ([]uploadRow, error) {
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='upload_destinations')").Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, selectUploads+" WHERE api_key != '' ORDER BY id")
	if err != nil {
		return nil, err
	}
	return collect(rows, func(rows *sql.Rows) (uploadRow, error) { return scanUpload(rows) })
}

type UploadEdit struct {
	KeepService bool
	Endpoint    *UploadEndpoint
	Name        *string
	APIKey      *string `json:"-"`
}

func (d *UploadDestinations) Edit(ctx context.Context, session string, v UploadVersion, edit UploadEdit) (UploadDestination, bool, error) {
	tx, err := d.begin(ctx, d.store.writer, session)
	if err != nil {
		return UploadDestination{}, false, err
	}
	defer rollback(tx)
	r, err := currentUpload(ctx, tx, v)
	if err != nil {
		return UploadDestination{}, false, err
	}
	if _, ok := d.policy[r.Endpoint.Service]; !ok {
		return UploadDestination{}, false, ErrUploadRefused
	}
	renamed := edit.Name != nil && *edit.Name != r.Name
	if renamed {
		if strings.TrimSpace(*edit.Name) == "" {
			return UploadDestination{}, false, ErrUploadRefused
		}
		r.Name = *edit.Name
	}
	if edit.Endpoint != nil && *edit.Endpoint != r.Endpoint {
		if r.Endpoint == gofile || edit.APIKey != nil || (edit.KeepService && edit.Endpoint.Service != r.Endpoint.Service) {
			return UploadDestination{}, false, ErrUploadRefused
		}
		r.Endpoint = *edit.Endpoint
		r.endpointJSON, err = d.encodeEndpoint(r.Endpoint)
		if err != nil {
			return UploadDestination{}, false, err
		}
		r.Version.Configuration = rand.Text()
		r.sealed = ""
	}
	if edit.APIKey != nil {
		if r.Endpoint.Service == "gofile" && *edit.APIKey != "" {
			return UploadDestination{}, false, ErrUploadRefused
		}
		r.Version.Credential = rand.Text()
		r.sealed, err = d.store.keys.Seal(r.scope(), *edit.APIKey)
		if err != nil {
			return UploadDestination{}, false, err
		}
	}
	if !renamed && v == r.Version {
		return d.status(r), false, nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE upload_destinations SET name=?,endpoint=?,configuration_revision=?,credential_revision=?,api_key=?
 WHERE id=?`, r.Name, r.endpointJSON, r.Version.Configuration, r.Version.Credential, r.sealed, v.ID)
	if err != nil {
		return UploadDestination{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return UploadDestination{}, false, err
	}
	return d.status(r), true, nil
}

func (d *UploadDestinations) Remove(ctx context.Context, session string, v UploadVersion) error {
	tx, err := d.begin(ctx, d.store.writer, session)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if _, err := currentUpload(ctx, tx, v); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM upload_destinations WHERE id=?", v.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *UploadDestinations) SaveGuest(ctx context.Context, session string, v UploadVersion, token string) (bool, error) {
	if _, ok := d.policy["gofile"]; !ok || token == "" || strings.ContainsFunc(token, func(r rune) bool { return r < 33 || r > 126 }) {
		return false, ErrUploadRefused
	}
	tx, err := d.begin(ctx, d.store.writer, session)
	if err != nil {
		return false, err
	}
	defer rollback(tx)
	r, err := currentUpload(ctx, tx, v)
	if err != nil {
		return false, err
	}
	if r.Endpoint != gofile {
		return false, ErrUploadRefused
	}
	if r.sealed != "" {
		return false, nil
	}
	sealed, err := d.store.keys.Seal(r.scope(), token)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE upload_destinations SET api_key=? WHERE id=?", sealed, v.ID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
