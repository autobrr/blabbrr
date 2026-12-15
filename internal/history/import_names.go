package history

import (
	"cmp"
	"context"
	"database/sql"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type importName struct {
	id   int64
	key  []byte
	uses int64
}

type importNames map[string]*importName

func (names importNames) count(m Draft) {
	for _, text := range [...]string{string(m.Kind), m.Nick, domain.Fold(m.author())} {
		if len(text) < 4 || len(text) > 128 {
			continue
		}
		entry := names[text]
		if entry == nil {
			if len(names) >= 8192 {
				continue
			}
			entry = &importName{}
			names[strings.Clone(text)] = entry
		}
		entry.uses++
	}
}

func (names importNames) selectNames() {
	keys := slices.SortedFunc(maps.Keys(names), func(x, y string) int {
		return cmp.Or(cmp.Compare(names[y].uses, names[x].uses), cmp.Compare(x, y))
	})
	for i, name := range keys {
		entry := names[name]
		if entry.uses < 64 {
			delete(names, name)
			continue
		}
		entry.id = int64(i + 1)
		entry.key = strconv.AppendInt(nil, entry.id, 10)
	}
}

func (names importNames) save(ctx context.Context, tx *sql.Tx) error {
	if len(names) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO history_names(id,name,uses) VALUES(?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for text, entry := range names {
		if _, err := stmt.ExecContext(ctx, entry.id, text, entry.uses); err != nil {
			return err
		}
	}
	return nil
}

func (names importNames) field(text string) any {
	if entry := names[text]; entry != nil {
		return entry.key
	}
	return text
}

var insertWithNames = strings.Replace(importMessage, nameParameter, "?", 1)
