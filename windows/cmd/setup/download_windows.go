package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func downloadInstaller(path string) error {
	downloadClient := &http.Client{Timeout: 20 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || !(req.URL.Hostname() == "atol.ru" || strings.HasSuffix(req.URL.Hostname(), ".atol.ru")) || len(via) > 5 {
			return fmt.Errorf("Unexpected download host")
		}
		return nil
	}}
	response, err := downloadClient.Get(officialDownload)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || strings.Contains(response.Header.Get("Content-Type"), "text/") {
		return fmt.Errorf("Browser download required")
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(file, io.LimitReader(response.Body, 270000000))
	if err != nil {
		return err
	}
	if !hasHash(path, installerHash) {
		return fmt.Errorf("Installer verification failed")
	}
	return nil
}

// ATOL may require a normal browser download. Never bypass its browser challenge.
func awaitBrowserDownload(dirs []string) (string, error) {
	url, _ := syscall.UTF16PtrFromString(officialDownload)
	result, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW").Call(0, 0, uintptr(unsafe.Pointer(url)), 0, 0, 1)
	if result <= 32 {
		return "", fmt.Errorf("Не удалось открыть официальный сайт АТОЛ для загрузки.")
	}
	return waitForBrowserSetup(dirs, installerHash, browserDownloadStarted())
}
