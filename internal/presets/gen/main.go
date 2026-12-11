package main

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/s0up4200/blabbrr/internal/presets"
)

const autobrrModule = "github.com/autobrr/autobrr"

type definition struct {
	Name       string   `yaml:"name"`
	Identifier string   `yaml:"identifier"`
	URLs       []string `yaml:"urls"`
	IRC        *struct {
		Network  string `yaml:"network"`
		Server   string `yaml:"server"`
		Port     int    `yaml:"port"`
		TLS      bool   `yaml:"tls"`
		Settings []struct {
			Name     string `yaml:"name"`
			Type     string `yaml:"type"`
			Required bool   `yaml:"required"`
			Label    string `yaml:"label"`
			Help     string `yaml:"help"`
			Default  string `yaml:"default"`
		} `yaml:"settings"`
		Channels []struct {
			Name       string   `yaml:"name"`
			Announcers []string `yaml:"announcers"`
		} `yaml:"channels"`
	} `yaml:"irc"`
}

func main() {
	output := flag.String("out", "presets.json", "file to write")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, *output)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "presets gen:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, output string) error {
	moduleDir, version, err := autobrrModuleDir(ctx)
	if err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(moduleDir, "internal", "indexer", "definitions", "*.yaml"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no definitions under %s", moduleDir)
	}
	catalog := presets.Catalog{Source: autobrrModule + "@" + version}
	for _, file := range files {
		preset, ok, err := readDefinition(file)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		if ok {
			catalog.Presets = append(catalog.Presets, preset)
		}
	}
	slices.SortFunc(catalog.Presets, func(a, b presets.Preset) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	var encoded bytes.Buffer
	if err := json.MarshalWrite(&encoded, catalog, jsontext.WithIndent("  ")); err != nil {
		return err
	}
	encoded.WriteByte('\n')
	temporary := output + ".tmp"
	if err := os.WriteFile(temporary, encoded.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, output)
}

func autobrrModuleDir(ctx context.Context) (dir, version string, err error) {
	out, err := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Dir}}\t{{.Version}}", autobrrModule).Output()
	if err != nil {
		return "", "", fmt.Errorf("locate %s: %w", autobrrModule, err)
	}
	dir, version, found := strings.Cut(strings.TrimSpace(string(out)), "\t")
	if !found || dir == "" {
		return "", "", fmt.Errorf("%s is not downloaded; run go mod download", autobrrModule)
	}
	return dir, version, nil
}

func readDefinition(file string) (presets.Preset, bool, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return presets.Preset{}, false, err
	}
	var parsed definition
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		return presets.Preset{}, false, err
	}
	if parsed.IRC == nil || parsed.IRC.Server == "" {
		return presets.Preset{}, false, nil
	}
	preset := presets.Preset{
		ID:      strings.TrimSuffix(filepath.Base(file), ".yaml"),
		Name:    parsed.Name,
		Network: parsed.IRC.Network,
		Address: fmt.Sprintf("%s:%d", parsed.IRC.Server, parsed.IRC.Port),
		TLS:     parsed.IRC.TLS,
		Website: websiteOf(parsed.URLs),
	}
	for _, setting := range parsed.IRC.Settings {
		preset.Fields = append(preset.Fields, forPerson(presets.Field{
			Name:     setting.Name,
			Label:    setting.Label,
			Help:     setting.Help,
			Default:  setting.Default,
			Secret:   setting.Type == "secret",
			Required: setting.Required,
		}))
	}
	for _, channel := range parsed.IRC.Channels {
		preset.Announce = append(preset.Announce, channel.Name)
		for _, bot := range channel.Announcers {
			if !slices.Contains(preset.Bots, bot) {
				preset.Bots = append(preset.Bots, bot)
			}
		}
	}
	return preset, true, nil
}

func forPerson(field presets.Field) presets.Field {
	switch field.Name {
	case presets.FieldNick:
		field.Label = "Nick"
		field.Help = "Your nick in chat, usually your username on the site."
	case presets.FieldAccount:
		field.Label = "NickServ account"
		if field.Help == "" || forBots(field.Help) || strings.HasPrefix(field.Help, "NickServ account") {
			field.Help = "The account you registered with NickServ, usually your username on the site."
		}
	case presets.FieldPassword:
		field.Label = "NickServ password"
		if forBots(field.Help) || strings.EqualFold(field.Help, "NickServ password") {
			field.Help = ""
		}
	case presets.FieldInviteCommand:
		field.Fill = presets.Placeholders(field.Default)
		field.Help = "blabbrr sends this after it signs in, so you get into the channels."
		if bot, _, found := strings.Cut(field.Default, " "); found && bot != "" {
			field.Help = "blabbrr sends this to " + bot + " after it signs in, so you get into the channels."
		}
	default:
		if forBots(field.Help) {
			field.Help = ""
		}
	}
	return field
}

func forBots(help string) bool {
	lower := strings.ToLower(help)
	return strings.Contains(lower, "bot") || strings.Contains(lower, "autodl") || strings.Contains(lower, "autobrr") || strings.Contains(lower, "group your")
}

func websiteOf(urls []string) string {
	for _, raw := range urls {
		if parsed, err := url.Parse(raw); err == nil && parsed.Hostname() != "" {
			return strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
		}
	}
	return ""
}
