package main

import (
	"os"
	"path/filepath"
	"regexp"
)

var factoryNumber = regexp.MustCompile("^[0-9]{1,30}$")

// The Windows service keeps the same name and path. Inactive installations
// keep their original ACLs, protected key and journal together on this volume.
func deviceDirectory(active, number string) (string, error) {
	if !factoryNumber.MatchString(number) {
		return "", wrongDevice
	}
	return filepath.Clean(active) + "-ATOL-" + number, nil
}

func plainDirectory(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

// Called under the setup mutex after a cooperative idle exit. Never merge
// directories, overwrite an existing slot or remove evidence on failure.
func exchangeDirectories(active, parked, next string, move func(string, string) error) error {
	if _, err := os.Lstat(parked); !os.IsNotExist(err) || !plainDirectory(active) || !plainDirectory(next) {
		return conflict
	}
	if err := move(active, parked); err != nil {
		return conflict
	}
	if err := move(next, active); err != nil {
		if _, e := os.Lstat(active); !os.IsNotExist(e) || move(parked, active) != nil {
			return changeUnknown
		}
		return conflict
	}
	return nil
}
