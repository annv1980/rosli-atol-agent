package main

import (
	"fmt"
	geometry "image"
	"runtime"
	"testing"
	"unsafe"
)

// Exercise the real Windows painter in memory. No HWND, desktop capture,
// installation, service access or device calls are needed.
func TestWindowBorderGDI(t *testing.T) {
	for _, dpi := range []int{96, 120, 144, 168, 192} {
		t.Run(fmt.Sprint(dpi), func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			p := painter{windowFrame: windowFrame{dpi: dpi}}
			defer p.release()
			if !p.loadResources() {
				t.Fatal("cannot load installer fonts or artwork")
			}
			size := p.bounds().Size()
			dc := gdi("CreateCompatibleDC", 0)
			defer gdi("DeleteDC", dc)
			header := [10]uint32{40, uint32(size.X), uint32(-size.Y), 32<<16 | 1}
			var pixels uintptr
			bitmap := gdi("CreateDIBSection", dc, uintptr(unsafe.Pointer(&header[0])), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
			if dc == 0 || bitmap == 0 || pixels == 0 {
				t.Fatal("cannot allocate memory surface")
			}
			defer gdi("DeleteObject", bitmap)
			defer gdi("SelectObject", dc, gdi("SelectObject", dc, bitmap))
			for _, page := range []setupPage{connectPage, driverPage, connectingPage, checkingPage, waitingForDownload,
				installingPage, checkingPOSPage, connectedPage, posReadyPage, unconfirmed.page, deviceBusy.page, restartWait, restartReady("0001")} {
				p.background(dc, page.Icon)
				for _, c := range page.layout("1.0.0", p.measure(dc)) {
					r := p.panelRect(c.X, c.Y, c.W, c.H)
					state := gdi("SaveDC", dc)
					gdi("SetViewportOrgEx", dc, uintptr(r.Min.X), uintptr(r.Min.Y), 0)
					gdi("IntersectClipRect", dc, 0, 0, uintptr(r.Dx()), uintptr(r.Dy()))
					p.draw(dc, c, c.Role == accept, false)
					gdi("RestoreDC", dc, state)
				}
				checkWindowPixels(t, &p, dc, page)
			}
		})
	}
}

func checkWindowPixels(t *testing.T, p *painter, dc uintptr, page setupPage) {
	t.Helper()
	pixel := func(x, y int) uintptr { return gdi("GetPixel", dc, uintptr(x), uintptr(y)) }
	const green = 0x5c6921 // COLORREF for #21695c
	w, h := p.bounds().Dx(), p.bounds().Dy()
	edge := p.borderWidth()
	for i := 0; i <= edge; i++ {
		for _, at := range []geometry.Point{{w / 2, i}, {w - p.px(16), i}, {w / 2, h - 1 - i}, {i, h / 2}, {w - 1 - i, h / 2}} {
			if (pixel(at.X, at.Y) == green) != (i < edge) {
				t.Fatalf("%s: wrong border at %v", page.Title, at)
			}
		}
	}
	// Each row through the curved corner must contain the stroke even after
	// the close control has repainted its own portion of the header.
	for y := edge; y < edge+p.px(10); y++ {
		count := 0
		for x := w - edge - p.px(12); x < w; x++ {
			if pixel(x, y) == green {
				count++
			}
		}
		if count < edge {
			t.Fatalf("%s: broken top right corner at row %d", page.Title, y)
		}
	}
	if (page == connectedPage || page == posReadyPage) && pixel(edge+p.px(528), edge+p.px(274)) == 0xffffff {
		t.Fatal("missing close button")
	}
}
