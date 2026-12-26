package backlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/history"
)

type QuasselAccount struct {
	User     string
	Networks []QuasselNetwork

	snapshot *Snapshot
	postgres bool
}

type QuasselNetwork struct {
	ID                        int64
	Name                      string
	Connected                 bool
	Perform                   []string
	IdentifyService           string
	IdentifyPassword          string
	SASL                      bool
	SASLAccount, SASLPassword string
	Nick, Ident, Realname     string
	Certificate               bool
	Servers                   []QuasselServer
	Rooms                     []QuasselRoom
}

type QuasselServer struct {
	Host       string
	Port       int
	Password   string
	TLS        bool
	VerifyCert bool
	Proxy      bool
}

type QuasselRoom struct {
	history.ArchiveRoom
	Joined    bool
	Key       string
	Encrypted bool
}

type QuasselUserError struct {
	Wanted string
	Users  []string
}

func (e *QuasselUserError) Error() string {
	names := strings.Join(e.Users, ", ")
	if e.Wanted == "" {
		return "Quassel has several users: " + names
	}
	return fmt.Sprintf("Quassel has no user %q (it has %s)", e.Wanted, names)
}

func (a *QuasselAccount) Close() error { return a.snapshot.Close() }

func OpenQuasselAccount(ctx context.Context, path, user string) (*QuasselAccount, error) {
	var account *QuasselAccount
	snapshot, err := sqliteSnapshot(ctx, path, "Quassel", append(slices.Clone(quasselTables), quasselSettings...), func(tx *sql.Tx) (*Snapshot, error) {
		var err error
		account, err = readQuasselAccount(ctx, tx, user, 32)
		return &Snapshot{}, err
	})
	if err != nil {
		return nil, err
	}
	account.snapshot = snapshot
	return account, nil
}

func OpenQuasselPostgresAccount(ctx context.Context, pg Postgres, user string) (*QuasselAccount, error) {
	var account *QuasselAccount
	snapshot, err := postgresSnapshot(ctx, pg, append(slices.Clone(quasselTables), quasselSettings...), func(tx *sql.Tx) (*Snapshot, error) {
		var err error
		account, err = readQuasselAccount(ctx, tx, user, 31)
		return &Snapshot{}, err
	})
	if err != nil {
		return nil, err
	}
	account.snapshot = snapshot
	return account, nil
}

var quasselSettings = []string{"ircserver", "identity", "identity_nick"}

func quasselSettingsLayout(ctx context.Context, tx *sql.Tx, version int) error {
	num, flag, blob := "INTEGER", "INTEGER", "BLOB"
	if version == 31 {
		num, flag, blob = "INT4", "BOOL", "BYTEA"
	}
	for _, entry := range []struct {
		query string
		types []string
	}{
		{"SELECT identityid,perform,useautoidentify,autoidentifyservice,autoidentifypassword,usesasl,saslaccount,saslpassword,connected FROM network LIMIT 0",
			[]string{num, "TEXT", flag, "TEXT", "TEXT", flag, "TEXT", "TEXT", flag}},
		{"SELECT serverid,userid,networkid,hostname,port,password,ssl,sslverify,useproxy FROM ircserver LIMIT 0",
			[]string{num, num, num, "TEXT", num, "TEXT", flag, flag, flag}},
		{"SELECT identityid,userid,realname,ident,sslcert FROM identity LIMIT 0", []string{num, num, "TEXT", "TEXT", blob}},
		{"SELECT nickid,identityid,nick FROM identity_nick LIMIT 0", []string{num, num, "TEXT"}},
		{"SELECT key,joined,cipher FROM buffer LIMIT 0", []string{"TEXT", flag, "TEXT"}},
	} {
		if err := checkColumns(ctx, tx, version, entry.query, entry.types); err != nil {
			return err
		}
	}
	return nil
}

func readQuasselAccount(ctx context.Context, tx *sql.Tx, user string, version int) (*QuasselAccount, error) {
	if err := quasselSchema(ctx, tx, version); err != nil {
		return nil, err
	}
	if err := quasselSettingsLayout(ctx, tx, version); err != nil {
		return nil, err
	}
	owner, err := quasselUser(ctx, tx, user)
	if err != nil {
		return nil, err
	}
	account := &QuasselAccount{User: owner.Name, postgres: version == 31}
	if account.Networks, err = quasselNetworks(ctx, tx, owner.ID); err != nil {
		return nil, fmt.Errorf("read Quassel networks: %w", err)
	}
	byID := make(map[int64]*QuasselNetwork, len(account.Networks))
	for i := range account.Networks {
		byID[account.Networks[i].ID] = &account.Networks[i]
	}
	if err := quasselServers(ctx, tx, owner.ID, byID); err != nil {
		return nil, fmt.Errorf("read Quassel servers: %w", err)
	}
	if err := quasselRooms(ctx, tx, owner.ID, byID); err != nil {
		return nil, fmt.Errorf("read Quassel conversations: %w", err)
	}
	return account, nil
}

func quasselUser(ctx context.Context, tx *sql.Tx, wanted string) (Choice, error) {
	rows, err := tx.QueryContext(ctx, "SELECT userid,username FROM quasseluser ORDER BY username")
	if err != nil {
		return Choice{}, fmt.Errorf("list Quassel users: %w", err)
	}
	defer rows.Close()
	var users []Choice
	var names []string
	for rows.Next() {
		var user Choice
		if err := rows.Scan(&user.ID, &user.Name); err != nil {
			return Choice{}, fmt.Errorf("list Quassel users: %w", err)
		}
		users, names = append(users, user), append(names, user.Name)
	}
	if err := rows.Err(); err != nil {
		return Choice{}, fmt.Errorf("list Quassel users: %w", err)
	}
	if len(users) == 0 {
		return Choice{}, errors.New("the Quassel database has no users")
	}
	if wanted == "" && len(users) == 1 {
		return users[0], nil
	}
	for _, matches := range []func(Choice) bool{
		func(user Choice) bool { return user.Name == wanted },
		func(user Choice) bool { return strconv.FormatInt(user.ID, 10) == wanted },
	} {
		if i := slices.IndexFunc(users, matches); i >= 0 {
			return users[i], nil
		}
	}
	return Choice{}, &QuasselUserError{Wanted: wanted, Users: names}
}

func quasselNetworks(ctx context.Context, tx *sql.Tx, user int64) ([]QuasselNetwork, error) {
	rows, err := tx.QueryContext(ctx, `SELECT n.networkid,n.networkname,n.connected,coalesce(n.perform,''),n.useautoidentify,
 coalesce(n.autoidentifyservice,''),coalesce(n.autoidentifypassword,''),n.usesasl,coalesce(n.saslaccount,''),coalesce(n.saslpassword,''),
 coalesce((SELECT nick FROM identity_nick WHERE identityid=i.identityid ORDER BY nickid LIMIT 1),''),
 coalesce(i.ident,''),coalesce(i.realname,''),coalesce(length(i.sslcert),0)>0
 FROM network n LEFT JOIN identity i ON i.identityid=n.identityid AND i.userid=n.userid
 WHERE n.userid=$1 ORDER BY n.networkid`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var networks []QuasselNetwork
	for rows.Next() {
		var n QuasselNetwork
		var perform string
		var identifies bool
		if err := rows.Scan(&n.ID, &n.Name, &n.Connected, &perform, &identifies, &n.IdentifyService, &n.IdentifyPassword,
			&n.SASL, &n.SASLAccount, &n.SASLPassword, &n.Nick, &n.Ident, &n.Realname, &n.Certificate); err != nil {
			return nil, err
		}
		if !identifies {
			n.IdentifyService, n.IdentifyPassword = "", ""
		}
		n.Perform = strings.Split(perform, "\n")
		networks = append(networks, n)
	}
	return networks, rows.Err()
}

func quasselServers(ctx context.Context, tx *sql.Tx, user int64, networks map[int64]*QuasselNetwork) error {
	rows, err := tx.QueryContext(ctx, `SELECT networkid,hostname,port,coalesce(password,''),ssl,sslverify,useproxy
 FROM ircserver WHERE userid=$1 ORDER BY serverid`, user)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var s QuasselServer
		if err := rows.Scan(&id, &s.Host, &s.Port, &s.Password, &s.TLS, &s.VerifyCert, &s.Proxy); err != nil {
			return err
		}
		if network := networks[id]; network != nil {
			network.Servers = append(network.Servers, s)
		}
	}
	return rows.Err()
}

func quasselRooms(ctx context.Context, tx *sql.Tx, user int64, networks map[int64]*QuasselNetwork) error {
	rows, err := tx.QueryContext(ctx, `SELECT networkid,bufferid,buffername,buffertype,lastseenmsgid,joined,coalesce(key,''),coalesce(cipher,'')<>''
 FROM buffer WHERE userid=$1 ORDER BY bufferid`, user)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var kind int
		var r QuasselRoom
		if err := rows.Scan(&id, &r.ID, &r.Name, &kind, &r.ReadThrough, &r.Joined, &r.Key, &r.Encrypted); err != nil {
			return err
		}
		r.Kind, r.Name = quasselKind(kind, r.Name)
		if network := networks[id]; network != nil {
			network.Rooms = append(network.Rooms, r)
		}
	}
	return rows.Err()
}
