//go:build atol_native

package hardware

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Machine scope bridges the installer and LocalService. The per-service
// DACL is mandatory: machine DPAPI alone does not isolate local users.
func Prepare(dir string, sid *windows.SID, access Access) error {
	if !access.Valid() {
		return errors.New("invalid lab access")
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
	if err := create(filepath.Join(dir, ResultFile), sid, "FRFW", nil); err != nil {
		return err
	}
	return create(filepath.Join(dir, AccessFile), sid, "FR", unsafe.Slice(out.Data, out.Size))
}

func create(path string, sid *windows.SID, mask string, data []byte) error {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;" + mask + ";;;" + sid.String() + ")")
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

func Load(dir string) (Access, error) {
	var access Access
	raw, err := os.ReadFile(filepath.Join(dir, AccessFile))
	if err != nil {
		return access, err
	}
	if len(raw) == 0 || len(raw) > 16384 {
		return access, errors.New("invalid lab file")
	}
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return access, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	plain := unsafe.Slice(out.Data, out.Size)
	defer clear(plain)
	if json.Unmarshal(plain, &access) != nil || !access.Valid() {
		return Access{}, errors.New("invalid lab access")
	}
	return access, nil
}
