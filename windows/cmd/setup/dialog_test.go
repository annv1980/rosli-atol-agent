package main

import (
	"bytes"
	geometry "image"
	"image/png"
	"testing"
)

func TestOuterBorderKeepsTheWholePanelInside(t *testing.T) {
	for _, scale := range []struct{ dpi, edge, width, height int }{
		{96, 2, 636, 308}, {120, 3, 795, 385}, {144, 3, 954, 462},
		{168, 4, 1113, 539}, {192, 4, 1272, 616},
	} {
		f := windowFrame{dpi: scale.dpi}
		inner := f.bounds().Inset(scale.edge)
		if f.bounds().Min != (geometry.Point{}) || inner.Size() != geometry.Pt(scale.width, scale.height) ||
			f.panelRect(0, 0, panelWidth, panelHeight) != inner {
			t.Fatalf("DPI %d: border changed the panel %v", scale.dpi, inner)
		}
		for _, page := range []setupPage{connectPage, connectingPage, checkingPage, checkingPOSPage,
			connectedPage, posReadyPage, unconfirmed.page, reconnectPage("0001")} {
			items := page.layout("1.0.0", func(_ int, text string) int { return 6 * len([]rune(text)) })
			for _, c := range items {
				r := f.panelRect(c.X, c.Y, c.W, c.H)
				if r.Empty() || !r.In(inner) {
					t.Fatalf("DPI %d: control %v reaches the border: %v", scale.dpi, c, r)
				}
				if c.Role == cross && (r.Max.X != inner.Max.X || r.Min.Y != inner.Min.Y) {
					t.Fatalf("DPI %d: displaced close button %v", scale.dpi, r)
				}
			}
		}
	}
}

func TestEmbeddedWindowArt(t *testing.T) {
	for _, test := range []struct {
		data []byte
		w, h int
	}{
		{artFrame, panelWidth * 2, panelHeight * 2}, {artStates, len(stampOrder) * 116, 120}, {artButtons, 400, 76},
	} {
		c, err := png.DecodeConfig(bytes.NewReader(test.data))
		if err != nil || c.Width != test.w || c.Height != test.h {
			t.Fatal("invalid window asset", err, c)
		}
	}
}

func TestInstallerLicensesAreSeparate(t *testing.T) {
	for _, page := range []setupPage{connectPage, driverPage} {
		components := page.layout("1.0.0", func(_ int, text string) int { return 6 * len([]rune(text)) })
		count := map[control]int{}
		for _, c := range components {
			count[c.Role]++
			if c.X < 0 || c.Y < 0 || c.X+c.W > 636 || c.Y+c.H > 308 {
				t.Fatal(c)
			}
			if c.Role == prototype && (page.link(c.Role) != "https://github.com/annv1980/rosli-atol-agent" || c.Text != "Прототип на GitHub (Apache 2.0) ↗") {
				t.Fatal("wrong project")
			}
			if c.Role == terms && page.link(c.Role) != "https://integration.atol.ru/eula/" {
				t.Fatal("wrong license")
			}
			if c.Role != prototype && c.Role != terms && page.link(c.Role) != "" {
				t.Fatal("unexpected target")
			}
		}
		if count[accept] != 1 || count[dismiss] != 1 || count[terms] != 1 || count[cross] != 1 || (count[prototype] == 1) != page.Prototype {
			t.Fatal(count)
		}
	}
}
func TestOnlyExplicitActionConfirms(t *testing.T) {
	items := connectPage.layout("1.0.0", func(_ int, text string) int { return 6 * len([]rune(text)) })
	for index, c := range items {
		id := uintptr(firstControl + index)
		for _, got := range []control{selected(items, id, 0), selected(items, 1, id)} {
			if (got == accept) != (c.Role == accept) || c.Role.button() && got != c.Role {
				t.Fatal("unintended action", c.Text)
			}
		}
		if selected(items, 2, id) != dismiss {
			t.Fatal("Escape")
		}
	}
	if selected(items, 1, 0) == accept || selected(items, 999, 0) == accept {
		t.Fatal("unknown control")
	}
}
