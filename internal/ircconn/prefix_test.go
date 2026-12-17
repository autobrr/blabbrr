package ircconn

import (
	"strings"
	"testing"
)

func TestAChannelTypeIsNotTakenForAStatusPrefix(t *testing.T) {
	for _, check := range []struct {
		network  string
		support  map[string]string
		prefixes string
	}{
		{"a network that names nothing", map[string]string{}, "~&@%+"},
		{"a network with one channel type and no status messages", map[string]string{"CHANTYPES": "#", "PREFIX": "(ov)@+"}, "~&@%+"},
		{"a network where & and + start channel names", map[string]string{"CHANTYPES": "#&!+", "PREFIX": "(ov)@+"}, "~@%"},
		{"a network where + starts channel names and reaches the voiced", map[string]string{"CHANTYPES": "#+", "PREFIX": "(ov)@+", "STATUSMSG": "@+"}, "~&@%+"},
		{"a network with local channels and status messages", map[string]string{"CHANTYPES": "#&", "PREFIX": "(ov)@+", "STATUSMSG": "@+"}, "~@%+"},
		{"a network where & is a rank as well", map[string]string{"CHANTYPES": "#&", "PREFIX": "(qaohv)~&@%+", "STATUSMSG": "~&@%+"}, "~&@%+"},
		{"a network where & is a rank that no status message reaches", map[string]string{"CHANTYPES": "#&", "PREFIX": "(qaohv)~&@%+"}, "~@%+"},
		{"a network with a rank of its own", map[string]string{"CHANTYPES": "#", "PREFIX": "(Yov)!@+"}, "!~&@%+"},
	} {
		got := statusPrefixes(check.support)
		for _, mark := range "!~&@%+#" {
			if strings.ContainsRune(got, mark) != strings.ContainsRune(check.prefixes, mark) {
				t.Errorf("%s: %q as a status prefix = %t, want %t", check.network, mark, strings.ContainsRune(got, mark), strings.ContainsRune(check.prefixes, mark))
			}
		}
	}
}
