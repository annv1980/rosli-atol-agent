package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

// The short-lived personal trailer is excluded from the published checksum.
func matchesPackage(path, trailer, expected string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	base, _, ok := payloadBounds(file, trailer)
	if !ok {
		return false
	}
	sum := sha256.New()
	_, err = io.CopyN(sum, file, base)
	return err == nil && fmt.Sprintf("%x", sum.Sum(nil)) == expected
}

func payloadBounds(file *os.File, trailer string) (int64, int64, bool) {
	info, err := file.Stat()
	size := int64(4 + len(trailer))
	if err != nil || !info.Mode().IsRegular() || info.Size() <= size || info.Size() > imageLimit {
		return 0, 0, false
	}
	footer := make([]byte, size)
	if _, err = file.ReadAt(footer, info.Size()-size); err != nil || string(footer[4:]) != trailer {
		return 0, 0, false
	}
	length := int64(binary.LittleEndian.Uint32(footer))
	base := info.Size() - size - length
	if length < 1 || length > 1024 || base <= 0 {
		return 0, 0, false
	}
	return base, length, true
}
