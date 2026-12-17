package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestInviteReferencesMustBeComplete(t *testing.T) {
	incomplete := "Gate join ${secret:first} ${secret:unfinished"
	for _, line := range []string{incomplete, "Gate join ${secret:broken", "Gate join ${secret:broken${secret:next}"} {
		if err := CheckInvite(line); err == nil {
			t.Errorf("accepted a partial reference in %q", line)
		}
	}
	var config NetworkConfig
	config.AddPrivateInvite(incomplete, false)
	if lines, problems := config.InviteLines(false); len(problems) != 0 || !slices.Equal(lines, []string{incomplete}) {
		t.Fatal("an opaque imported command was interpreted as a template")
	}
}

func TestSavedSlashCommandsNeverBecomeMessageTargets(t *testing.T) {
	var config NetworkConfig
	config.AddPrivateInvite(" /oper reader disposable-password", false)
	config.AddInvite("/msg OperServ login ${secret:key}", true)
	config.Secrets.Put(InviteSecretField("key"), "disposable-key")
	for _, once := range []bool{false, true} {
		config.AddInvite("Gate invite /room", once)
		lines, problems := config.InviteLines(once)
		if !slices.Equal(lines, []string{"Gate invite /room"}) || len(problems) != 1 || !strings.Contains(problems[0], "without /msg") || strings.Contains(problems[0], "disposable-") {
			t.Fatalf("once=%v: want only the valid bot message and one redacted error", once)
		}
	}
}

func TestInviteExpansionFitsOneLine(t *testing.T) {
	var config NetworkConfig
	config.AddInvite("Gate ${secret:k}${secret:k}", true)
	config.AddInvite("Gate ${secret:k}${secret:k}!", true)
	config.AddInvite("Gate "+strings.Repeat("${secret:large}", 1700), true)
	config.AddInvite("Gate ${secret:k} ${secret:unfinished", true)
	key := strings.Repeat("ø", 121)
	config.Secrets.Put(InviteSecretField("k"), key)
	config.Secrets.Put(InviteSecretField("large"), strings.Repeat("disposable", 3000))
	lines, problems := config.InviteLines(true)
	if !slices.Equal(lines, []string{"Gate " + key + key, "Gate " + key + key + "!"}) || len(problems) != 2 || strings.Contains(strings.Join(problems, ""), "disposable") {
		t.Fatalf("got %d commands and %d errors, want two accepted lines and two redacted errors", len(lines), len(problems))
	}
}
