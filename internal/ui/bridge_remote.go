//go:build windows

package ui

import (
	"strings"
	"sync/atomic"
	"time"

	"github.com/lxn/walk"
	winapi "github.com/lxn/win"

	"mxpyrd/internal/platform"
)

// v2.0 test4: the remote session window is a Wails page (title bar with the
// session tabs, a fixed toolbar row, status bar). The picture stays the
// native graphics-card view: each tab's screen widget is taken out of the
// hidden walk window and made a child of the Wails window, placed over the
// page's picture area. The walk session window keeps every control and all
// the logic, hidden; the page presses its buttons.

// Hooks the Wails front end sets for the session window.
var (
	RemoteOpenHook       func() // show (or create) the Wails session window
	RemoteCloseHook      func() // hide it (all sessions closed)
	RemoteFullscreenHook func() // toggle its fullscreen
)

// remoteMode reports whether the session window is the Wails page.
func remoteMode() bool { return Headless && RemoteOpenHook != nil }

// UIRemoteTab is one session tab in the title bar.
type UIRemoteTab struct {
	Title  string `json:"title"`
	State  string `json:"state"` // ok, busy, err, idle
	Active bool   `json:"active"`
}

// UIRemoteButton is one toolbar button of the active tab.
type UIRemoteButton struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Tip     string `json:"tip"`
	Enabled bool   `json:"enabled"`
	Visible bool   `json:"visible"`
	Menu    bool   `json:"menu"`
	On      bool   `json:"on"`
}

// UIRemoteState is the whole session window.
type UIRemoteState struct {
	Open      bool             `json:"open"`
	Tabs      []UIRemoteTab    `json:"tabs"`
	Buttons   []UIRemoteButton `json:"buttons"`
	Status    string           `json:"status"`
	StatusTip string           `json:"statusTip"`
	State     string           `json:"state"`
	Notice    UINotice         `json:"notice"`
}

func colorState(text string, c walk.Color) string {
	switch c {
	case colorOK:
		return "ok"
	case colorErr:
		return "err"
	}
	if strings.Contains(text, "正在") || strings.Contains(text, "连接中") || strings.Contains(text, "重连") {
		return "busy"
	}
	return "idle"
}

// buttons lists the tab's toolbar in the order of the walk toolbar.
func (t *remoteTab) buttons() []struct {
	id   string
	btn  *walk.PushButton
	menu bool
} {
	return []struct {
		id   string
		btn  *walk.PushButton
		menu bool
	}{
		{"quality", t.qualityBtn, true},
		{"res", t.resBtn, true},
		{"fps", t.fpsBtn, true},
		{"kbps", t.kbpsBtn, true},
		{"audio", t.audioBtn, false},
		{"color", t.colorBtn, false},
		{"privacy", t.privacyBtn, true},
		{"rec", t.recBtn, false},
		{"monitor", t.monitorBtn, false},
		{"sas", t.sasBtn, false},
		{"lock", t.lockBtn, false},
		{"full", t.fullBtn, false},
		{"disconnect", t.disconnectBtn, false},
	}
}

// UIRemoteState reads the session window for the page.
func (a *App) UIRemoteState() (UIRemoteState, error) {
	var st UIRemoteState
	err := a.call(3*time.Second, func() {
		m := a.sessions
		if m == nil || m.win == nil {
			return
		}
		st.Open = true
		st.Notice = a.notices["remote"]
		cur := -1
		if m.tabs != nil {
			cur = m.tabs.CurrentIndex()
		}
		for i, t := range m.pages {
			title := t.addr
			if t.page != nil {
				title = t.page.Title()
			}
			st.Tabs = append(st.Tabs, UIRemoteTab{Title: title, State: colorState(t.statusText, t.statusColor), Active: i == cur})
		}
		if cur < 0 || cur >= len(m.pages) {
			return
		}
		t := m.pages[cur]
		st.Status = t.statusText
		st.StatusTip = t.statusTip
		st.State = colorState(t.statusText, t.statusColor)
		for _, b := range t.buttons() {
			if b.btn == nil {
				continue
			}
			text := b.btn.Text()
			st.Buttons = append(st.Buttons, UIRemoteButton{
				ID: b.id, Text: strings.TrimSuffix(text, " ▼"), Tip: b.btn.ToolTipText(),
				Enabled: b.btn.Enabled(), Visible: styleVisible(b.btn.Handle()), Menu: b.menu || strings.HasSuffix(text, "▼"),
				On: strings.HasSuffix(text, "：开") || strings.Contains(text, "录屏中"),
			})
		}
	})
	return st, err
}

// UIRemoteAction runs a click of the page: "tab"/"close" take a tab index,
// "btn" a button id with the screen point (x, y) a menu opens at.
func (a *App) UIRemoteAction(action string, idx int, id string, x, y int) {
	a.Do(func() {
		m := a.sessions
		if m == nil || m.win == nil {
			return
		}
		switch action {
		case "tab":
			if idx >= 0 && idx < len(m.pages) && m.tabs != nil {
				_ = m.tabs.SetCurrentIndex(idx)
				m.refreshActive()
			}
		case "close":
			if idx >= 0 && idx < len(m.pages) {
				m.closeTab(m.pages[idx], "", colorIdle)
			}
		case "closeall":
			m.app.logf("会话窗口关闭：断开所有会话并关闭窗口")
			m.closeWindow()
		case "btn":
			cur := m.tabs.CurrentIndex()
			if cur < 0 || cur >= len(m.pages) {
				return
			}
			for _, b := range m.pages[cur].buttons() {
				if b.id != id || b.btn == nil || !b.btn.Enabled() {
					continue
				}
				if x >= 0 && m.host != 0 {
					pt := winapi.POINT{X: int32(x), Y: int32(y)}
					winapi.ClientToScreen(m.host, &pt)
					m.menuX, m.menuY = pt.X, pt.Y
				}
				h := b.btn.Handle()
				// The button's own click handler (walk reflects BN_CLICKED
				// to the button), exactly as a real click.
				winapi.SendMessage(h, winapi.WM_COMMAND, uintptr(winapi.BN_CLICKED)<<16, uintptr(h))
				m.menuX, m.menuY = -1, -1
				return
			}
		}
	})
}

// UIRemoteAttach gives the Wails window's handle.
//
// test8: the pictures are no longer children of the Wails window. A child
// window owned by the walk thread inside a window of the Wails thread ties
// the two threads' input together (and DXGI presents through the parent):
// test4 hung both, black picture and a window that could not be moved.
// Each picture is now its own top-level tool window on the walk thread,
// kept over the page's picture area, just above the Wails window.
func (a *App) UIRemoteAttach(hwnd uintptr) {
	a.Do(func() {
		m := a.sessions
		if m == nil {
			return
		}
		first := m.host == 0
		m.host = winapi.HWND(hwnd)
		for _, t := range m.pages {
			m.adopt(t)
		}
		if m.hook != nil && m.host != 0 {
			m.hook.SetTarget(m.host)
		}
		m.placeScreens()
		if first {
			go m.follow(a)
		}
	})
}

// follow keeps the picture on the page while the Wails window moves,
// resizes, minimises or goes behind other windows.
func (m *sessionManager) follow(a *App) {
	t := time.NewTicker(30 * time.Millisecond)
	defer t.Stop()
	var busy atomic.Bool
	for range t.C {
		if a.closing.Load() {
			return
		}
		if !busy.CompareAndSwap(false, true) {
			continue
		}
		a.Do(func() {
			busy.Store(false)
			m.placeScreens()
		})
	}
}

// UIRemoteArea is the picture area of the page in client pixels.
func (a *App) UIRemoteArea(x, y, w, h int) {
	a.Do(func() {
		m := a.sessions
		if m == nil {
			return
		}
		m.area = [4]int32{int32(x), int32(y), int32(w), int32(h)}
		m.placeScreens()
	})
}

// adopt takes a tab's screen out of the walk page and makes it a top-level
// tool window (no parent, no owner, no taskbar button).
func (m *sessionManager) adopt(t *remoteTab) {
	if t.screen == nil || m.host == 0 {
		return
	}
	h := t.screen.Handle()
	if t.adopted {
		return
	}
	t.adopted = true
	if t.page != nil && t.page.Children().Index(t.screen) >= 0 {
		_ = t.page.Children().Remove(t.screen)
	}
	winapi.ShowWindow(h, winapi.SW_HIDE)
	style := uint32(winapi.GetWindowLong(h, winapi.GWL_STYLE))
	style &^= winapi.WS_CHILD | winapi.WS_CAPTION | winapi.WS_THICKFRAME
	style |= winapi.WS_POPUP | winapi.WS_CLIPCHILDREN
	winapi.SetWindowLong(h, winapi.GWL_STYLE, int32(style))
	ex := uint32(winapi.GetWindowLong(h, winapi.GWL_EXSTYLE))
	ex |= winapi.WS_EX_TOOLWINDOW
	ex &^= winapi.WS_EX_APPWINDOW
	winapi.SetWindowLong(h, winapi.GWL_EXSTYLE, int32(ex))
	winapi.SetParent(h, 0)
	winapi.SetWindowLong(h, winapi.GWL_HWNDPARENT, 0)
}

// placeScreens puts the active tab's screen over the picture area, right
// above the Wails window in the z-order, and hides the others (and all of
// them while the Wails window is hidden or minimised).
func (m *sessionManager) placeScreens() {
	if !remoteMode() || m.host == 0 {
		return
	}
	cur := -1
	if m.tabs != nil {
		cur = m.tabs.CurrentIndex()
	}
	hostShown := winapi.IsWindowVisible(m.host) && !winapi.IsIconic(m.host)
	for i, t := range m.pages {
		if t.screen == nil || !t.adopted {
			continue
		}
		h := t.screen.Handle()
		if i != cur || !hostShown || m.area[2] <= 0 || m.area[3] <= 0 {
			if winapi.IsWindowVisible(h) {
				winapi.ShowWindow(h, winapi.SW_HIDE)
			}
			continue
		}
		pt := winapi.POINT{X: m.area[0], Y: m.area[1]}
		winapi.ClientToScreen(m.host, &pt)
		var r winapi.RECT
		winapi.GetWindowRect(h, &r)
		visible := winapi.IsWindowVisible(h)
		same := visible && r.Left == pt.X && r.Top == pt.Y && r.Right-r.Left == m.area[2] && r.Bottom-r.Top == m.area[3]
		// Directly above the Wails window: under every window that is
		// above it, over the page.
		above := winapi.GetWindow(m.host, winapi.GW_HWNDPREV)
		zok := above == h
		if same && zok {
			continue
		}
		flags := uint32(winapi.SWP_NOACTIVATE | winapi.SWP_SHOWWINDOW | winapi.SWP_NOOWNERZORDER)
		after := above
		if zok {
			flags |= winapi.SWP_NOZORDER
		} else if after == 0 {
			after = winapi.HWND_TOP
		}
		winapi.SetWindowPos(h, after, pt.X, pt.Y, m.area[2], m.area[3], flags)
		if !same {
			t.screen.Invalidate()
		}
	}
}

// raiseScreen keeps the active picture over the page.
func (m *sessionManager) raiseScreen() { m.placeScreens() }

// disposeScreen frees a screen that no longer lives in its walk page.
func (m *sessionManager) disposeScreen(t *remoteTab) {
	if t.screen == nil || t.screen.IsDisposed() {
		return
	}
	if t.page != nil && t.page.Children().Index(t.screen) >= 0 {
		return // still in the page: the page disposes it
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				m.app.logf("释放画面出错（已忽略）：%v", r)
			}
		}()
		winapi.ShowWindow(t.screen.Handle(), winapi.SW_HIDE)
		t.screen.Dispose()
	}()
}

// showMenuAt opens a toolbar menu under the page's button.
func (m *sessionManager) showMenuAt(items []string, checked int) int {
	owner := m.host
	if cur := m.tabs.CurrentIndex(); cur >= 0 && cur < len(m.pages) && m.pages[cur].screen != nil {
		owner = m.pages[cur].screen.Handle()
	}
	x, y := m.menuX, m.menuY
	if x < 0 {
		var p winapi.POINT
		winapi.GetCursorPos(&p)
		x, y = p.X, p.Y
	}
	if m.hook != nil {
		m.hook.SetSuspended(true)
		defer m.hook.SetSuspended(false)
	}
	return platform.ShowPopupMenuAt(owner, x, y, items, checked)
}

// styleVisible is the control's own visible flag (walk's Visible() is
// false for everything in the hidden walk window).
func styleVisible(h winapi.HWND) bool {
	return uint32(winapi.GetWindowLong(h, winapi.GWL_STYLE))&winapi.WS_VISIBLE != 0
}
