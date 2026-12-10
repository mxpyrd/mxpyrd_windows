//go:build windows

package ui

import (
	"github.com/lxn/walk"
	"github.com/lxn/win"
)

// v1.32 托盘：the classic window gets a tray icon, so a program started by
// 开机自启动 (main window hidden) can be opened from there.
func (a *App) initTray() {
	ni, err := walk.NewNotifyIcon(a.mw)
	if err != nil {
		a.logf("创建托盘图标失败：%v", err)
		return
	}
	if icon, err := walk.NewIconFromResourceId(2); err == nil {
		_ = ni.SetIcon(icon)
	}
	_ = ni.SetToolTip("墨雪飘影远程")
	ni.MouseDown().Attach(func(x, y int, button walk.MouseButton) {
		if button == walk.LeftButton {
			a.showMainWindow()
		}
	})
	add := func(text string, fn func()) {
		act := walk.NewAction()
		_ = act.SetText(text)
		act.Triggered().Attach(fn)
		_ = ni.ContextMenu().Actions().Add(act)
	}
	add("打开主界面", a.showMainWindow)
	add("设置", func() { a.showMainWindow(); a.openSettings() })
	_ = ni.ContextMenu().Actions().Add(walk.NewSeparatorAction())
	add("退出", func() { _ = a.mw.Close() })
	_ = ni.SetVisible(true)
	a.tray = ni
}

// showMainWindow brings the main window up (first time centred).
func (a *App) showMainWindow() {
	if !a.mw.Visible() {
		if !a.shownOnce {
			centerOnScreen(a.mw)
		}
		a.mw.Show()
	}
	a.shownOnce = true
	h := a.mw.Handle()
	if win.IsIconic(h) {
		win.ShowWindow(h, win.SW_RESTORE)
	}
	win.SetForegroundWindow(h)
}

func (a *App) disposeTray() {
	if a.tray != nil {
		_ = a.tray.Dispose()
		a.tray = nil
	}
}
