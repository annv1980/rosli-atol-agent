package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Kept next to the executable, outside the immutable fiscal journal.
// A request only permits reading. It never contains service credentials.
type RestartRequest struct {
	ID, Public, Serial, Device, Receipt string
	PID                                 uint32
	Created                             int64
}

func (r RestartRequest) valid(a Access) bool {
	return a.Valid() && uuid.MatchString(r.ID) && r.Public == a.Public && r.Serial == a.Serial && r.Device == a.Device &&
		(r.Receipt == "" || uuid.MatchString(r.Receipt)) && r.PID != 0 && r.Created > 0
}

func restartFile(dir string) string { return filepath.Join(dir, "RosliAtolExample.recovery") }

func LoadRestart(dir string, a Access) (RestartRequest, error) {
	var request RestartRequest
	name := restartFile(dir)
	stat, err := os.Lstat(name)
	if err != nil {
		return request, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > 1024 {
		return request, errResponse
	}
	data, err := os.ReadFile(name)
	if err != nil || decode(data, &request) != nil || !request.valid(a) {
		return RestartRequest{}, errResponse
	}
	return request, nil
}

func (r RestartRequest) Store(dir string, a Access) bool {
	if !r.valid(a) {
		return false
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return false
	}
	// Publish only a complete request. A crash or short write cannot leave
	// a partial gate that prevents a healthy worker from starting.
	file, err := os.CreateTemp(dir, ".restart-*")
	if err != nil {
		return false
	}
	defer os.Remove(file.Name())
	return writeAndSync(file, raw) == nil && os.Link(file.Name(), restartFile(dir)) == nil
}

func (r RestartRequest) Release(dir string, a Access) bool {
	saved, err := LoadRestart(dir, a)
	return err == nil && saved == r && os.Remove(restartFile(dir)) == nil
}
