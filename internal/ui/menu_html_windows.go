//go:build windows

package ui

import (
	"syscall"

	winapi "github.com/lxn/win"
)

// v2.2 test4: toolbar menus of the Wails session window are drawn by the
// page (dark, closes on an outside click) instead of a native popup menu,
// which had no style, could not be dismissed by clicking elsewhere (its
// owner was not the foreground window) and let the dismissing click open
// the next menu. While the list is open the picture window gets a hole
// where the list is, since the picture is a window above the page.
//
// v2.2 test5: the menu no longer blocks. test4 waited for the choice in a
// nested message loop, but walk runs Synchronize'd work only from its own
// main loop, so every call from the page (RemoteState, State, the answer
// itself) waited behind the open menu: the list never appeared and the
// interface froze until the 2-minute give-up. Now opening the menu only
// records it; the page's answer runs the button's follow-up.

// UIRemoteMenu is the open toolbar menu, as RemoteState reports it.
type UIRemoteMenu struct {
	Seq     int      `json:"seq"`
	Items   []string `json:"items"`
	Checked int      `json:"checked"`
	X       int32    `json:"x"` // anchor in the page's client pixels (centre, top)
	Y       int32    `json:"y"`
}

type htmlMenu struct {
	UIRemoteMenu
	then func(int)
	done bool
}

var (
	gdi32mh          = syscall.NewLazyDLL("gdi32.dll")
	user32mh         = syscall.NewLazyDLL("user32.dll")
	procCreateRectRg = gdi32mh.NewProc("CreateRectRgn")
	procCombineRgn   = gdi32mh.NewProc("CombineRgn")
	procDeleteObj    = gdi32mh.NewProc("DeleteObject")
	procSetWindowRgn = user32mh.NewProc("SetWindowRgn")
)

// htmlMenuOpen shows a page-drawn menu and returns at once; then runs on
// the walk thread when the page answers (-1 for cancelled). A menu still
// open is dropped (its follow-up gets -1).
func (m *sessionManager) htmlMenuOpen(items []string, checked int, then func(int)) {
	var pt winapi.POINT
	switch {
	case m.menuX >= 0:
		pt = winapi.POINT{X: m.menuX, Y: m.menuY}
		winapi.ScreenToClient(m.host, &pt)
	case m.chainOK:
		// A submenu opened from the 「画面 ▼」 list: same place.
		pt = m.chainPt
	default:
		winapi.GetCursorPos(&pt)
		winapi.ScreenToClient(m.host, &pt)
	}
	if old := m.menu; old != nil && !old.done {
		old.done = true
		m.menu = nil
		if old.then != nil {
			old.then(-1)
		}
	}
	m.menuSeq++
	m.menu = &htmlMenu{UIRemoteMenu: UIRemoteMenu{Seq: m.menuSeq, Items: items, Checked: checked, X: pt.X, Y: pt.Y}, then: then}
	if m.hook != nil {
		m.hook.SetSuspended(true)
	}
}

// closeHTMLMenu forgets the open menu without running its follow-up
// (window closing, tab gone).
func (m *sessionManager) closeHTMLMenu() {
	if m.menu == nil {
		return
	}
	m.menu.done = true
	m.menu = nil
	m.menuHole(0, 0, 0, 0)
	if m.hook != nil {
		m.hook.SetSuspended(false)
	}
}

// UIRemoteMenu answers the open menu: idx is the chosen item, -1 cancels.
func (a *App) UIRemoteMenu(seq, idx int) {
	a.Do(func() {
		m := a.sessions
		if m == nil || m.menu == nil || m.menu.Seq != seq || m.menu.done {
			return
		}
		mm := m.menu
		if idx < -1 || idx >= len(mm.Items) {
			idx = -1
		}
		mm.done = true
		m.menu = nil
		m.menuHole(0, 0, 0, 0)
		if m.hook != nil {
			m.hook.SetSuspended(false)
		}
		if mm.then == nil || m.win == nil || m.win.IsDisposed() {
			return
		}
		m.chainPt, m.chainOK = winapi.POINT{X: mm.X, Y: mm.Y}, true
		defer func() { m.chainOK = false }()
		mm.then(idx)
	})
}

// UIRemoteMenuHole cuts the open list's rectangle (page client pixels) out
// of the picture window; w or h 0 restores it.
func (a *App) UIRemoteMenuHole(x, y, w, h int) {
	a.Do(func() {
		m := a.sessions
		if m == nil {
			return
		}
		if m.menu == nil {
			w, h = 0, 0
		}
		m.menuHole(int32(x), int32(y), int32(w), int32(h))
	})
}

func (m *sessionManager) menuHole(x, y, w, h int32) {
	if m.tabs == nil || m.host == 0 {
		return
	}
	cur := m.tabs.CurrentIndex()
	if cur < 0 || cur >= len(m.pages) || m.pages[cur].screen == nil {
		return
	}
	hw := m.pages[cur].screen.Handle()
	if w <= 0 || h <= 0 {
		if m.holed {
			procSetWindowRgn.Call(uintptr(hw), 0, 1)
			m.holed = false
		}
		return
	}
	pt := winapi.POINT{X: x, Y: y}
	winapi.ClientToScreen(m.host, &pt)
	var r winapi.RECT
	winapi.GetWindowRect(hw, &r)
	full, _, _ := procCreateRectRg.Call(0, 0, uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top))
	hx, hy := pt.X-r.Left, pt.Y-r.Top
	hole, _, _ := procCreateRectRg.Call(uintptr(hx), uintptr(hy), uintptr(hx+w), uintptr(hy+h))
	if full == 0 || hole == 0 {
		return
	}
	const rgnDiff = 4
	procCombineRgn.Call(full, full, hole, rgnDiff)
	procDeleteObj.Call(hole)
	// The system owns the region from here on.
	procSetWindowRgn.Call(uintptr(hw), full, 1)
	m.holed = true
}
