package bouncer

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

type ConnectRowSetting struct {
	domain.ConnectRow
	State domain.SecretState `json:"state"`
}

type ConnectRowEdit struct {
	ID   string  `json:"id"`
	Text *string `json:"text"`
}

type ConnectSettings struct {
	Revision     string                        `json:"revision"`
	Enabled      bool                          `json:"enabled"`
	SaveOperator bool                          `json:"saveOperator"`
	Operator     domain.SecretState            `json:"operator"`
	Rows         []ConnectRowSetting           `json:"rows"`
	Secrets      map[string]domain.SecretState `json:"secrets"`
}

type ConnectEdit struct {
	Revision         string            `json:"revision"`
	Enabled          bool              `json:"enabled"`
	SaveOperator     bool              `json:"saveOperator"`
	OperatorPassword *string           `json:"operatorPassword"`
	Rows             []ConnectRowEdit  `json:"rows"`
	Secrets          map[string]string `json:"secrets"`
	Destination      *struct {
		Address string `json:"address"`
		TLS     bool   `json:"tls"`
		Account string `json:"account"`
		Nick    string `json:"nick"`
	} `json:"destination"`
}

func (edit *ConnectEdit) confirms(c *domain.NetworkConfig) bool {
	d := edit.Destination
	return d != nil && d.Address == c.Address && d.TLS == c.TLS && d.Account == c.Account && d.Nick == c.Nick
}

func connectSettings(c domain.NetworkConfig) ConnectSettings {
	p := c.OnConnect
	settings := ConnectSettings{Revision: p.Revision, Enabled: p.Enabled, SaveOperator: p.SaveOperator, Operator: c.Secrets.State(domain.ConnectField(domain.OperatorKey)), Rows: []ConnectRowSetting{}, Secrets: map[string]domain.SecretState{}}
	for _, row := range p.Rows {
		item := ConnectRowSetting{ConnectRow: row, State: domain.SecretNone}
		if row.Template == "" {
			item.State = c.Secrets.State(domain.ConnectField(row.SecretName()))
		}
		settings.Rows = append(settings.Rows, item)
		for _, name := range domain.SecretReferences(row.Template) {
			if name != domain.OperatorKey {
				settings.Secrets[name] = c.Secrets.State(domain.ConnectField(name))
			}
		}
	}
	return settings
}

func applyConnect(c *domain.NetworkConfig, before domain.NetworkConfig, edit *ConnectEdit) error {
	changed := before.Address != c.Address || before.TLS != c.TLS || before.Account != c.Account ||
		before.Secrets.ServerPassword != c.Secrets.ServerPassword ||
		strings.Contains(c.Account, "/") && before.Secrets.AccountPassword != c.Secrets.AccountPassword ||
		before.Nick != c.Nick && (strings.Contains(before.Nick, "/") || strings.Contains(c.Nick, "/"))
	old := before.OnConnect
	if changed && len(old.Rows) > 0 && (edit == nil || len(edit.Rows) > 0) {
		if edit == nil || !edit.confirms(c) {
			return errors.New("confirm the server and sign-in settings for On connect")
		}
	}
	if edit == nil {
		if changed {
			c.OnConnect.Revision = rand.Text()
		}
		return nil
	}
	if edit.Revision != old.Revision {
		return errors.New("the On connect list changed. Open Edit network again")
	}
	if edit.Rows == nil || len(edit.Rows) > 32 || edit.Enabled && len(edit.Rows) == 0 {
		return errors.New("enter 1 to 32 commands to run on connect")
	}
	saved := map[string]domain.ConnectRow{}
	for _, row := range old.Rows {
		saved[row.ID] = row
	}
	next := domain.ConnectPlan{Enabled: edit.Enabled, SaveOperator: edit.SaveOperator, Revision: old.Revision}
	used := map[string]bool{}
	for i, input := range edit.Rows {
		row, ok := saved[input.ID]
		if !ok && (input.ID != "" || input.Text == nil) {
			return errors.New("the On connect list changed. Open Edit network again")
		}
		delete(saved, input.ID)
		if input.Text != nil {
			text := *input.Text
			if text == "" {
				return fmt.Errorf("check On connect step %d needs a command", i+1)
			}
			if text != row.Template {
				row = domain.ConnectRow{ID: rand.Text(), Template: text}
				if strings.HasPrefix(strings.ToLower(text), "/msg ") && !strings.Contains(text, "${secret:") {
					row.Template = ""
					c.Secrets.Replace(domain.ConnectField(row.SecretName()), text)
				}
			}
		}
		if row.Template == "" {
			used[row.SecretName()] = true
		}
		for _, name := range domain.SecretReferences(row.Template) {
			used[name] = true
		}
		next.Rows = append(next.Rows, row)
	}
	if edit.SaveOperator && !used[domain.OperatorKey] || !edit.SaveOperator && edit.OperatorPassword != nil {
		return errors.New("save the IRC operator password only with an /oper command and permission to reuse it")
	}
	if edit.OperatorPassword != nil {
		c.Secrets.Replace(domain.ConnectField(domain.OperatorKey), *edit.OperatorPassword)
	}
	if !edit.SaveOperator {
		delete(used, domain.OperatorKey)
	}
	for name, value := range edit.Secrets {
		if !used[name] || name == domain.OperatorKey || !domain.ValidSecretName(name) || strings.ContainsAny(value, "\r\n\x00") {
			return errors.New("enter a single line for each named On connect key")
		}
		c.Secrets.Replace(domain.ConnectField(name), value)
	}
	for _, row := range old.Rows {
		names := domain.SecretReferences(row.Template)
		if row.Template == "" {
			names = []string{row.SecretName()}
		}
		for _, name := range names {
			if !used[name] {
				c.Secrets.Replace(domain.ConnectField(name), "")
			}
		}
	}
	if changed || next.Enabled != old.Enabled || next.SaveOperator != old.SaveOperator || !slices.Equal(next.Rows, old.Rows) || !maps.Equal(c.Secrets.Connect, before.Secrets.Connect) || !slices.Equal(c.Secrets.Unreadable, before.Secrets.Unreadable) {
		next.Revision = rand.Text()
	}
	c.OnConnect = next
	if next.Revision != old.Revision || c.Nick != before.Nick {
		_, err := ircconn.PrepareOnConnect(*c)
		return err
	}
	return nil
}
