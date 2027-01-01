package main

import (
	_ "embed"
	"slices"
)

// From the approved installer artwork. No text, fonts or external resources
// other than the Rosli signature are included in these images.
var (
	//go:embed art/frame.png
	artFrame []byte
	//go:embed art/states.png
	artStates []byte
	//go:embed art/buttons.png
	artButtons []byte
)
var stampOrder = []string{"install", "ok", "error", "warn", "info", "wait", "start", "refresh", "link", "up", "back"}

func stampIndex(icon string) int {
	return max(0, slices.Index(stampOrder, icon))
}
