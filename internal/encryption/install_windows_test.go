package encryption

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsKeyFileChecksTheActualDACL(t *testing.T) {
	for _, spec := range []string{"O:SYD:P(A;;FA;;;SY)(A;;FR;;;WD)", "O:SYD:P(A;;FA;;;SY)(A;;FW;;;BU)"} {
		sd, err := windows.SecurityDescriptorFromString(spec)
		if err != nil {
			t.Fatal(err)
		}
		if checkOwner(sd, nil) == nil {
			t.Error("accepted a shared key file")
		}
	}
}
