package encryption

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func privateTemp(path string) (*os.File, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	id := user.User.Sid.String()
	// Protect the DACL at creation so the file never inherits broader access.
	sd, err := windows.SecurityDescriptorFromString("O:" + id + "D:P(A;;FA;;;" + id + ")")
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	name := filepath.Join(filepath.Dir(path), ".blabbrr-"+rand.Text())
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE|windows.READ_CONTROL, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), name)
	if err := checkOwner(windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, fileSecurity)); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return nil, err
	}
	return f, nil
}

const fileSecurity = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION

// CheckKeyFilePermissions warns if the file grants anyone but its owner access.
func CheckKeyFilePermissions(path string) error {
	return checkOwner(windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, fileSecurity))
}

func checkOwner(sd *windows.SECURITY_DESCRIPTOR, err error) error {
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if acl == nil || owner == nil {
		return errors.New("key file has no access restrictions")
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !owner.Equals((*windows.SID)(unsafe.Pointer(&ace.SidStart))) {
			return errors.New("key file access is not limited to its owner")
		}
	}
	return nil
}

func installKey(tmp, path string, replace bool) error {
	from, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	return windows.MoveFileEx(from, to, flags)
}
