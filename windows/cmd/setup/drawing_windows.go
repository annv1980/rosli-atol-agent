package main

import (
	"bytes"
	geometry "image"
	"image/png"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	userDLL = windows.NewLazySystemDLL("user32.dll")
	gdiDLL  = windows.NewLazySystemDLL("gdi32.dll")
)

//go:uintptrescapes
func user(name string, args ...uintptr) uintptr {
	r, _, _ := userDLL.NewProc(name).Call(args...)
	return r
}

//go:uintptrescapes
func gdi(name string, args ...uintptr) uintptr {
	r, _, _ := gdiDLL.NewProc(name).Call(args...)
	return r
}

func wide(text string) *uint16 {
	p, _ := windows.UTF16PtrFromString(text)
	return p
}

type bitmap struct {
	header [10]uint32 // BITMAPINFOHEADER for top-down 32-bit BI_RGB
	pixels []byte
}

func (b *bitmap) load(raw []byte) bool {
	im, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	b.header = [10]uint32{40, uint32(w), uint32(-h), 32<<16 | 1}
	b.pixels = make([]byte, 0, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, blue, _ := im.At(x, y).RGBA()
			b.pixels = append(b.pixels, byte(blue>>8), byte(g>>8), byte(r>>8), 0)
		}
	}
	return true
}

// Only the decorative artwork is rasterized. The atlas is supplied at 2x.
func (b *bitmap) paint(dc uintptr, dst, src geometry.Rectangle) {
	gdi("SetStretchBltMode", dc, 4)
	gdi("SetBrushOrgEx", dc, 0, 0, 0)
	// StretchDIBits selects a partial source rectangle from the lower edge.
	// Keep the destination top-down and convert only the source origin.
	sourceY := -int(int32(b.header[2])) - 2*src.Max.Y
	gdi("StretchDIBits", dc, uintptr(dst.Min.X), uintptr(dst.Min.Y), uintptr(dst.Dx()), uintptr(dst.Dy()),
		uintptr(2*src.Min.X), uintptr(sourceY), uintptr(2*src.Dx()), uintptr(2*src.Dy()),
		uintptr(unsafe.Pointer(&b.pixels[0])), uintptr(unsafe.Pointer(&b.header)), 0, 0xCC0020)
}

type painter struct {
	windowFrame
	fonts                  map[int]uintptr
	frame, states, buttons bitmap
}

func (p *painter) outline(x, y int) uintptr {
	size := p.bounds().Size()
	diameter := uintptr(p.px(20) + 2*p.borderWidth())
	return gdi("CreateRoundRectRgn", uintptr(-x), uintptr(-y), uintptr(size.X+1-x), uintptr(size.Y+1-y), diameter, diameter)
}

func (p *painter) border(dc uintptr, x, y int) {
	region := p.outline(x, y)
	brush := gdi("CreateSolidBrush", colorRef(atolGreen))
	stroke := uintptr(p.borderWidth())
	gdi("FrameRgn", dc, region, brush, stroke, stroke)
	gdi("DeleteObject", brush)
	gdi("DeleteObject", region)
}

func colorRef(rgb uint32) uintptr {
	return uintptr(rgb>>16 | (rgb & 0xff00) | (rgb&255)<<16)
}

func (p *painter) init(hwnd uintptr) bool {
	dpi := userDLL.NewProc("GetDpiForWindow")
	p.dpi = 96
	if dpi.Find() == nil {
		if d, _, _ := dpi.Call(hwnd); d != 0 {
			p.dpi = int(d)
		}
	}
	return p.loadResources()
}

func (p *painter) loadResources() bool {
	p.fonts = make(map[int]uintptr)
	for _, pt := range []int{9, 10, 15} {
		font := gdi("CreateFontW", uintptr(-((p.dpi*pt + 36) / 72)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
		if font == 0 {
			return false
		}
		p.fonts[pt] = font
	}
	return p.frame.load(artFrame) && p.states.load(artStates) && p.buttons.load(artButtons)
}
func (p *painter) release() {
	defer func() { *p = painter{} }()
	for _, font := range p.fonts {
		gdi("DeleteObject", font)
	}
}

// Measure on the target display, including advances of trailing spaces.
func (p *painter) measure(dc uintptr) textWidth {
	return func(points int, text string) int {
		font := gdi("SelectObject", dc, p.fonts[points])
		defer gdi("SelectObject", dc, font)
		s, _ := windows.UTF16FromString(text)
		var size [2]int32
		gdi("GetTextExtentPoint32W", dc, uintptr(unsafe.Pointer(&s[0])), uintptr(len(s)-1), uintptr(unsafe.Pointer(&size)))
		return (int(size[0])*96 + p.dpi - 1) / p.dpi
	}
}
func (p *painter) background(dc uintptr, icon string) {
	p.frame.paint(dc, p.panelRect(0, 0, panelWidth, panelHeight), geometry.Rect(0, 0, panelWidth, panelHeight))
	x := stampIndex(icon) * 58
	p.states.paint(dc, p.panelRect(89, 138, 58, 60), geometry.Rect(x, 0, x+58, 60))
	p.border(dc, 0, 0)
}

func (p *painter) draw(dc uintptr, c component, focused, pressed bool) {
	state := gdi("SaveDC", dc)
	defer gdi("RestoreDC", dc, state)
	r := p.panelRect(c.X, c.Y, c.W, c.H)
	w, h := r.Dx(), r.Dy()
	rect := windows.Rect{Right: int32(w), Bottom: int32(h)}
	flags := uintptr(0x800 | 0x20 | 0x4) // no mnemonics, single line, vertically centered
	dst := geometry.Rect(0, 0, w, h)
	switch c.Role {
	case busyBar:
		p.line(dc, 0, 0, w, h, 0xefe9e1)
		p.line(dc, w*34/100, 0, w*30/100, h, 0xcb781b)
		return
	case divider:
		p.line(dc, 0, 0, w, h, 0xdad5cd)
		return
	case accept, dismiss:
		slice := geometry.Rect(2, 2, 104, 36)
		if c.Role == dismiss {
			slice = geometry.Rect(110, 2, 192, 36)
		}
		p.buttons.paint(dc, dst, slice)
		flags |= 1
	default:
		p.frame.paint(dc, dst, geometry.Rect(c.X, c.Y, c.X+c.W, c.Y+c.H))
	}
	if c.Role == cross {
		// The owner-drawn close button overlaps the rounded top-right corner.
		p.border(dc, r.Min.X, r.Min.Y)
		return
	}
	if pressed {
		rect.Top += 2
	}
	gdi("SelectObject", dc, p.fonts[c.Points])
	gdi("SetBkMode", dc, 1)
	gdi("SetTextColor", dc, colorRef(c.Ink))
	user("DrawTextW", dc, uintptr(unsafe.Pointer(wide(c.Text))), ^uintptr(0), uintptr(unsafe.Pointer(&rect)), flags)
	if c.Role == terms {
		p.line(dc, 0, p.px(18), w, 1, 0xaeb4a0)
	}
	if focused {
		margin := int32(p.px(2))
		rect = windows.Rect{Left: margin, Top: margin, Right: int32(w) - margin, Bottom: int32(h) - margin}
		user("DrawFocusRect", dc, uintptr(unsafe.Pointer(&rect)))
	}
}
func (p *painter) line(dc uintptr, x, y, w, h int, rgb uintptr) {
	rect := windows.Rect{Left: int32(x), Top: int32(y), Right: int32(x + w), Bottom: int32(y + h)}
	brush := gdi("CreateSolidBrush", rgb)
	user("FillRect", dc, uintptr(unsafe.Pointer(&rect)), brush)
	gdi("DeleteObject", brush)
}
