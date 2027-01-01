package windowsservice

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"golang.org/x/sys/windows"
)

// Machine scope bridges the installer and LocalService. The per-service
// DACL is mandatory: machine DPAPI alone does not isolate local users.
func writeAccess(path string, sid *windows.SID, access agent.Access) error {
	if !access.Valid() {
		return errors.New("invalid service access")
	}
	raw, err := json.Marshal(access)
	if err != nil {
		return err
	}
	defer clear(raw)
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_LOCAL_MACHINE|windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return create(path, sid, unsafe.Slice(out.Data, out.Size))
}

func Prepare(dir string, sid *windows.SID, access agent.Access) error {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1201bf;;;" + sid.String() + ")")
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	name, err := windows.UTF16PtrFromString(filepath.Join(dir, JournalDir))
	if err != nil {
		return err
	}
	if err := windows.CreateDirectory(name, &sa); err != nil {
		return err
	}
	return writeAccess(filepath.Join(dir, AccessFile), sid, access)
}

// Replace only a protected access file for the same service. Never rewrite
// the application, create a second service, remove the journal or stop work.
func Renew(dir string, next agent.Access) (agent.Access, error) {
	saved, err := Load(dir)
	if err != nil {
		return saved, err
	}
	updated, ok := saved.Renew(next)
	if !ok {
		return saved, errors.New("different service")
	}
	if saved == updated {
		return saved, nil
	}
	sid, _, _, err := windows.LookupSID("", "NT SERVICE\\"+Name)
	if err != nil {
		return saved, err
	}
	path := filepath.Join(dir, updated.ID+".tmp")
	if err := writeAccess(path, sid, updated); err != nil {
		return saved, err
	}
	if err := os.Rename(path, filepath.Join(dir, AccessFile)); err != nil {
		os.Remove(path)
		return saved, err
	}
	return updated, nil
}

func create(path string, sid *windows.SID, data []byte) error {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;" + sid.String() + ")")
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(handle), path)
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		os.Remove(path)
	}
	return err
}

func Load(dir string) (agent.Access, error) {
	var access agent.Access
	raw, err := os.ReadFile(filepath.Join(dir, AccessFile))
	if err != nil {
		return access, err
	}
	if len(raw) == 0 || len(raw) > 16384 {
		return access, errors.New("invalid service file")
	}
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return access, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	plain := unsafe.Slice(out.Data, out.Size)
	defer clear(plain)
	if json.Unmarshal(plain, &access) != nil || !access.Valid() || !agent.LoadEnvironment(dir, access) {
		return agent.Access{}, errors.New("invalid service access")
	}
	return access, nil
}

const Name = "RosliAtolExample"
const JournalDir = "journal"
const AccessFile = "access.bin"

// The worker command is private to the service, including on shared PCs.
func Authorized() bool {
	sid, _, _, err := windows.LookupSID("", `NT SERVICE\`+Name)
	if err != nil {
		return false
	}
	member, err := windows.Token(0).IsMember(sid)
	return err == nil && member
}
