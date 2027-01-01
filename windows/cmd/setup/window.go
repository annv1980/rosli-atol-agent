package main

import geometry "image"

// Keep the panel and its image coordinates unchanged inside the outer border.
type windowFrame struct{ dpi int }

const atolGreen = 0x21695c

func (f windowFrame) px(n int) int { return (f.dpi*n + 48) / 96 }

func (f windowFrame) borderWidth() int { return f.px(2) }

func (f windowFrame) panelRect(x, y, w, h int) geometry.Rectangle {
	edge := f.borderWidth()
	return geometry.Rect(f.px(x), f.px(y), f.px(x+w), f.px(y+h)).Add(geometry.Pt(edge, edge))
}

func (f windowFrame) bounds() geometry.Rectangle {
	return f.panelRect(0, 0, panelWidth, panelHeight).Inset(-f.borderWidth())
}
