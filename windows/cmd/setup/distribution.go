package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Version-specific Windows x64 distribution, verified against the official download center.
const officialDownload = "https://fs.atol.ru/_layouts/15/atol.templates/Handlers/FileHandler.ashx?guid=dba7f10b-f2b3-4f2e-9be4-8b583381572c&webUrl="
const installerHash = "05da21fc25e7d31717ad5c017aa01e3ab887996e31f886372cc019c7568cf0fc"

var setupName = regexp.MustCompile(`(?i)^KKT10-10\.10\.9\.0-windows64-setup(?: \(\d+\))?\.exe$`)

// A previous attempt may already have finished downloading the exact official release.
// Ignore old invalid files here, but always check the private copy before executing it.
func prepareSetup(target string, dirs []string, expected string, download func(string) error, browse func([]string) (string, error)) error {
	if path, _ := findDownloadedSetup(dirs, expected); path != "" {
		return copyVerifiedSetup(path, target, expected)
	}
	if err := download(target); err == nil {
		return nil
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	path, err := browse(dirs)
	if err != nil {
		return err
	}
	return copyVerifiedSetup(path, target, expected)
}

func hasHash(path, expected string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	h := sha256.New()
	if _, err = io.Copy(h, file); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == expected
}

// Browser temporary downloads never match. A renamed duplicate must still pass the full hash check.
// The browser being open does not prove that the correct installer was
// downloaded. Only a verified file can advance the UI to the next check.
func waitForBrowserSetup(dirs []string, expected string, ready func()) (string, error) {
	until := time.Now().Add(20 * time.Minute)
	for time.Now().Before(until) {
		path, err := findDownloadedSetup(dirs, expected)
		if err != nil {
			return "", err
		}
		if path != "" {
			ready()
			return path, nil
		}
		time.Sleep(2 * time.Second)
	}
	return "", fmt.Errorf("Не удалось найти скачанный установщик АТОЛ 10.10.9.0. Скачайте его через Росли и дождитесь завершения загрузки в браузере.")
}

func findDownloadedSetup(dirs []string, expectedHash string) (string, error) {
	var invalid string
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.IsDir() || !setupName.MatchString(entry.Name()) {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			if hasHash(path, expectedHash) {
				return path, nil
			}
			invalid = entry.Name()
		}
	}
	if invalid != "" {
		return "", fmt.Errorf("Файл %s не прошёл проверку АТОЛ 10.10.9.0. Дождитесь завершения загрузки; если файл уже скачан полностью, скачайте установщик заново из Росли.", invalid)
	}
	return "", nil
}

// Copy into our private temporary directory and validate again before executing anything.
func copyVerifiedSetup(source, target, expectedHash string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, io.LimitReader(input, 270000000))
	closeErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if !hasHash(target, expectedHash) {
		return fmt.Errorf("Загруженный установщик не соответствует проверенному выпуску АТОЛ 10.10.9.0. Установка остановлена.")
	}
	return nil
}
