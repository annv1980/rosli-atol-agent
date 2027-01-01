package main

import (
	"runtime"
	"unsafe"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"golang.org/x/sys/windows"
)

// DialogBox supplies the native keyboard loop. Real BUTTON and STATIC
// controls carry their text for accessibility, including the two links.
type setupDialog struct {
	pages   <-chan setupPage
	painted chan<- struct{}
	page    setupPage
	canvas  painter
	items   []component
}

var progress progressView

func showPage(page setupPage) bool {
	progress.finish()
	return (&setupDialog{page: page}).run()
}

func displayStage(page setupPage) {
	if progress.update(page) {
		if !page.Busy {
			// Leave the result in the same window until the user closes it.
			<-progress.closed
			progress.finish()
		}
	} else if page.Busy {
		startProgress(page)
	} else {
		showPage(page)
	}
}

func startProgress(page setupPage) bool {
	return progress.start(func(pages <-chan setupPage, painted chan<- struct{}) {
		(&setupDialog{page: page, pages: pages, painted: painted}).run()
	})
}

func browserDownloadStarted() func() {
	displayStage(waitingForDownload)
	return func() { displayStage(checkingPage) }
}

func (ui *setupDialog) run() bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer ui.canvas.release()
	// Empty, centered WS_POPUP. Size and children are measured at WM_INITDIALOG.
	template := [7]uint32{0x82000a00, 0x40000}
	callback := windows.NewCallback(ui.event)
	result := user("DialogBoxIndirectParamW", 0, uintptr(unsafe.Pointer(&template)), 0, callback, 0)
	runtime.KeepAlive(ui)
	return result == 1 && ui.page.Action != ""
}

func (d *setupDialog) create(hwnd uintptr) bool {
	if !d.canvas.init(hwnd) {
		return false
	}
	user("SetWindowTextW", hwnd, uintptr(unsafe.Pointer(wide(caption))))
	size := d.canvas.bounds().Size()
	w, h := size.X, size.Y
	var b windows.Rect
	user("GetWindowRect", hwnd, uintptr(unsafe.Pointer(&b)))
	user("SetWindowPos", hwnd, 0, uintptr(int(b.Left)-w/2), uintptr(int(b.Top)-h/2), uintptr(w), uintptr(h), 0x14)
	corner := d.canvas.outline(0, 0)
	if user("SetWindowRgn", hwnd, corner, 0) == 0 {
		gdi("DeleteObject", corner)
	}
	return d.controls(hwnd)
}

func (d *setupDialog) controls(hwnd uintptr) bool {
	dc := user("GetDC", hwnd)
	if dc == 0 {
		return false
	}
	d.items = d.page.layout(agent.Version, d.canvas.measure(dc))
	user("ReleaseDC", hwnd, dc)
	var focus uintptr
	for i, c := range d.items {
		class, style := "STATIC", uintptr(0x5000000D) // SS_OWNERDRAW
		if c.Role.button() {
			class, style = "BUTTON", 0x5001000B // WS_TABSTOP | BS_OWNERDRAW
		}
		r := d.canvas.panelRect(c.X, c.Y, c.W, c.H)
		child := user("CreateWindowExW", 0, uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide(c.Text))), style,
			uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Dx()), uintptr(r.Dy()), hwnd, uintptr(i+firstControl), 0, 0)
		if child == 0 {
			return false
		}
		if c.Role == accept {
			focus = child
		}
	}
	if focus != 0 {
		user("SetFocus", focus)
	}
	return true
}

func (d *setupDialog) paintStage(hwnd uintptr) {
	// RDW_INVALIDATE | RDW_ERASE | RDW_ALLCHILDREN | RDW_UPDATENOW.
	if user("RedrawWindow", hwnd, 0, 0, 0x185) == 0 {
		user("EndDialog", hwnd, 0)
		return
	}
	d.painted <- struct{}{}
}

func (d *setupDialog) advance(hwnd uintptr) {
	select {
	case page, ok := <-d.pages:
		if !ok {
			user("EndDialog", hwnd, 0)
			return
		}
		for i := range d.items {
			user("DestroyWindow", user("GetDlgItem", hwnd, uintptr(i+firstControl)))
		}
		d.page = page
		if !d.controls(hwnd) {
			user("EndDialog", hwnd, 0)
			return
		}
		d.paintStage(hwnd)
	default:
	}
}

func (d *setupDialog) command(hwnd, id uintptr) {
	var focus uintptr
	if id == 1 {
		if button := user("GetFocus"); button != 0 {
			focus = user("GetDlgCtrlID", button)
		}
	}
	role := selected(d.items, id, focus)
	if url := d.page.link(role); url != "" {
		// Links never supply installation consent or contain handoff data.
		_ = windows.ShellExecute(windows.Handle(hwnd), wide("open"), wide(url), nil, nil, 1)
		return
	}
	switch role {
	case accept:
		user("EndDialog", hwnd, 1)
	case dismiss, cross:
		user("EndDialog", hwnd, 0)
	}
}

func (d *setupDialog) event(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case 0x110: // WM_INITDIALOG
		if !d.create(hwnd) || (d.pages != nil && user("SetTimer", hwnd, 1, 50, 0) == 0) {
			user("EndDialog", hwnd, 0)
		} else if d.pages != nil {
			user("ShowWindow", hwnd, 1)
			d.paintStage(hwnd)
		}
		return 0
	case 0x113: // WM_TIMER on this window alone, even if a previous HWND was reused
		d.advance(hwnd)
		return 1
	case 0x14: // WM_ERASEBKGND
		if len(d.items) > 0 {
			d.canvas.background(wp, d.page.Icon)
			return 1
		}
	case 0x2b: // WM_DRAWITEM
		index := int(wp) - firstControl
		if index < 0 || index >= len(d.items) {
			return 0
		}
		child := user("GetDlgItem", hwnd, wp)
		if child == 0 {
			return 0
		}
		dc := user("GetDC", child)
		if dc == 0 {
			return 0
		}
		defer user("ReleaseDC", child, dc)
		c := d.items[index]
		pressed := c.Role.button() && user("SendMessageW", child, 0xf2, 0, 0)&4 != 0
		focus := user("GetFocus") == child && user("SendMessageW", child, 0x129, 0, 0)&1 == 0
		d.canvas.draw(dc, c, focus, pressed)
		return 1
	case 0x111: // WM_COMMAND, BN_CLICKED only
		if wp>>16 == 0 {
			d.command(hwnd, wp&0xffff)
			return 1
		}
	case 0x10: // WM_CLOSE
		user("EndDialog", hwnd, 0)
		return 1
	case 0x201: // drag the caption
		if int(lp>>16&0xffff) < d.canvas.borderWidth()+d.canvas.px(40) {
			user("SendMessageW", hwnd, 0xa1, 2, 0)
			return 1
		}
	}
	return 0
}
