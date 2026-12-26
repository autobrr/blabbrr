package mentions_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/mentions"
)

func rule(t *testing.T, words ...string) mentions.Rule {
	t.Helper()
	made, err := mentions.NewRule(words)
	if err != nil {
		t.Fatalf("NewRule(%q): %v", words, err)
	}
	return made
}

func TestYourNickPingsOnlyAsAWholeWord(t *testing.T) {
	cases := []struct {
		text, nick string
		want       bool
	}{
		{"silt: ping", "silt", true},
		{"hey SILT, you there?", "silt", true},
		{"ping silt", "silt", true},
		{"(silt)", "silt", true},
		{"silty sand", "silt", false},
		{"river_silt is here", "silt", false},
		{"silt2 joined", "silt", false},
		{"silt’s server is down", "silt", true},
		{"she said “silt”", "silt", true},
		{"ask silt—or mira", "silt", true},
		{"thanks silt🎉", "silt", true},
		{"silté is someone else", "silt", false},
		{"silte\u0301 too", "silte", false},
		{"nothing here", "silt", false},
		{"nick[away] left", "nick{away}", true},
		{"anything at all", "", false},
		{"", "silt", false},
	}
	empty := rule(t)
	for _, check := range cases {
		if _, got := empty.Find(check.text, check.nick); got != check.want {
			t.Errorf("Find(%q, %q) = %v, want %v", check.text, check.nick, got, check.want)
		}
	}
}

func TestWordsPingAsWholeWordsInAnyCase(t *testing.T) {
	words := rule(t, "qui", "release day", "Ærøskøbing")
	cases := []struct {
		text, want string
	}{
		{"is QUI up yet?", "qui"},
		{"qui-gon is a bot", ""},
		{"quiet in here", ""},
		{"quiet now, but qui is up", "qui"},
		{"it is Release  Day soon", ""},
		{"it is RELEASE DAY soon", "release day"},
		{"ferry to ærøskøbing!", "Ærøskøbing"},
		{"ferry to ærøskøbingx", ""},
		{"nothing to see", ""},
	}
	for _, check := range cases {
		match, found := words.Find(check.text, "silt")
		if found != (check.want != "") || match.Word != check.want {
			t.Errorf("Find(%q) = %+v %v, want %q", check.text, match, found, check.want)
		}
	}
}

func TestAMatchSaysWhereItIsInTheOriginalText(t *testing.T) {
	words := rule(t, "qui")
	for _, text := range []string{"ÆØÅ then QUI", "\xff\xfe broken QUI", "KK QUI"} {
		match, found := words.Find(text, "")
		if !found || text[match.Start:match.End] != "QUI" {
			t.Errorf("in %q the match %+v should cover QUI", text, match)
		}
	}
	match, _ := words.Find("silt and qui", "silt")
	if match.Word != "silt" || match.Start != 0 || match.End != 4 {
		t.Errorf("your nick wins over the words, got %+v", match)
	}
}

func TestTheListIsCleanedBeforeItIsKept(t *testing.T) {
	got := rule(t, "  qui ", "QUI", "", "   ", "release\t  day", "autobrr").Words()
	if want := []string{"qui", "release day", "autobrr"}; !slices.Equal(got, want) {
		t.Errorf("want %q, got %q", want, got)
	}
	if got := rule(t).Words(); got == nil || len(got) != 0 {
		t.Errorf("no words is an empty list, not nil, got %#v", got)
	}
}

func TestAListThatWouldMisbehaveIsRefused(t *testing.T) {
	many := make([]string, mentions.MaxWords+1)
	for index := range many {
		many[index] = "word" + strings.Repeat("x", index)
	}
	for name, words := range map[string][]string{
		"too short": {"a"},
		"too long":  {strings.Repeat("é", mentions.MaxRunes+1)},
		"too many":  many,
	} {
		if _, err := mentions.NewRule(words); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := mentions.NewRule([]string{"ab", strings.Repeat("é", mentions.MaxRunes)}); err != nil {
		t.Errorf("the limits themselves are allowed: %v", err)
	}
}
