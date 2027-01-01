package main

import "strings"

// Measurements are in logical pixels at 96 DPI. The same layout drives
// native controls and the offline geometry checks.
type component struct {
	Role               control
	Text               string
	X, Y, W, H, Points int
	Ink                uint32
}

type textWidth func(points int, text string) int

func (p setupPage) layout(version string, width textWidth) []component {
	items := []component{{label, caption, 40, 0, 550, 40, 9, 0x192027}}
	add := func(role control, text string, x, y, w, h, points int, ink uint32) {
		items = append(items, component{role, text, x, y, w, h, points, ink})
	}
	version = "Установщик " + version
	vw := width(9, version)
	add(label, version, 92, 266, vw+2, 16, 9, 0x5d676e)
	if p.Prototype {
		add(divider, "", 92+vw+11, 266, 1, 16, 9, 0xcdd5da)
		add(prototype, "Прототип на GitHub (Apache 2.0) ↗", 92+vw+23, 262, 211, 24, 9, atolGreen)
	}

	first := len(items)
	y := 0
	lines := func(text string, pt, height int, ink uint32) {
		for _, line := range wrapText(text, pt, 446, width) {
			add(label, line, 160, y, 446, height, pt, ink)
			y += height
		}
	}
	lines(p.Title, 15, 27, 0x151c20)
	if p.Prototype {
		add(label, "Windows 10/11 x64  •  USB", 160, y+4, 446, 18, 9, 0x56626a)
		y += 35
	} else if p.Body != "" {
		y += 9
	}
	lines(p.Body, 10, 20, 0x24292c)
	if p.Detail != "" {
		y += 12
		lines(p.Detail, 10, 20, 0x24292c)
	}
	if p.Reason != "" {
		y += 12
		lines(p.Reason, 9, 20, 0x525d63)
	}
	if p.License {
		const intro = "Устанавливая драйвер, вы принимаете "
		w := width(10, intro)
		add(label, intro, 160, y+12, w, 20, 10, 0x3e474b)
		linkWidth := width(10, "условия АТОЛ")
		add(terms, "условия АТОЛ", 160+w, y+12, linkWidth, 20, 10, atolGreen)
		add(label, ".", 160+w+linkWidth, y+12, 7, 20, 10, 0x3e474b)
		y += 32
	}
	if p.Busy {
		y += 22
		add(busyBar, "", 160, y, 446, 3, 9, 0x1b78cb)
		y += 3
	}
	for i := first; i < len(items); i++ {
		items[i].Y += 40 + (198-y-2)/2
	}
	if p.Action != "" {
		w := max(102, width(10, p.Action)+34)
		add(accept, p.Action, 527-w, 257, w, 34, 10, 0xffffff)
		add(dismiss, "Отмена", 536, 257, 82, 34, 10, 0x172125)
	} else if !p.Busy {
		add(accept, "Закрыть", 516, 257, 102, 34, 10, 0xffffff)
	}
	add(cross, "Закрыть", 590, 0, 46, 34, 9, 0x192027)
	return items
}

func wrapText(text string, points, available int, width textWidth) []string {
	var lines []string
	var line string
	for _, word := range strings.Fields(text) {
		if line == "" {
			line = word
			continue
		}
		next := line + " " + word
		if width(points, next) > available {
			lines = append(lines, line)
			line = word
		} else {
			line = next
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}
