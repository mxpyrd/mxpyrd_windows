//go:build windows

package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"github.com/lxn/walk"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"mxpyrd/internal/platform"
	"mxpyrd/internal/service"
)

// 开机自启动 (v2.3 test3) is two things switched together: the system
// service (StartAutomatic, so the sign-in screen can be unlocked remotely
// right after power-on) and a Task Scheduler task that runs at the user's
// sign-in with the highest rights the account has (administrator without a
// UAC prompt). The program starts with -autostart, so the main window stays
// hidden and only the tray icon shows. Creating or deleting the task needs
// administrator rights; the settings check box offers to restart as
// administrator when they are missing (see autorunToggled).
//
// test1 used the current user's Run key (no administrator rights, but the
// program then started with normal rights); an elevated start moves such an
// entry to the task.
const (
	autorunKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	autorunValue = "mxpy_rd"
	// AutostartFlag is the command-line switch the task passes.
	AutostartFlag     = "-autostart"
	autorunTaskPrefix = "mxpy_rd_autostart_"
)

// autorunUser is the account the task is for: the SID handed over by the
// non-elevated copy (-autostart-sid, so a standard user who elevated with
// another account still gets the task for themselves), else this process's.
func (a *App) autorunUser() string {
	if a.autorunSID != "" {
		return a.autorunSID
	}
	return currentUserSID()
}

func autorunTaskName(sid string) string { return autorunTaskPrefix + sid }

// autorunTarget is the exe, arguments and working folder for this exe and
// config file.
func (a *App) autorunTarget() (exe, args, dir string, err error) {
	exe, err = os.Executable()
	if err != nil {
		return
	}
	if p, e := filepath.EvalSymlinks(exe); e == nil {
		exe = p
	}
	args = AutostartFlag
	if a.fileCfg != nil && a.fileCfg.path != "" {
		if p, e := filepath.Abs(a.fileCfg.path); e == nil {
			args += " -config " + windows.EscapeArg(p)
		}
	}
	dir = filepath.Dir(exe)
	return
}

func schtasks(args ...string) error {
	cmd := exec.Command("schtasks.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.CombinedOutput()
	if err != nil {
		if s := strings.TrimSpace(oemText(out)); s != "" {
			return &autorunError{msg: s}
		}
	}
	return err
}

var procMultiByteToWideChar = windows.NewLazySystemDLL("kernel32.dll").NewProc("MultiByteToWideChar")

// oemText decodes console output (OEM code page, e.g. GBK).
func oemText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	const cpOEM = 1
	n, _, _ := procMultiByteToWideChar.Call(cpOEM, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, 0)
	if n == 0 {
		return string(b)
	}
	w := make([]uint16, n)
	procMultiByteToWideChar.Call(cpOEM, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&w[0])), n)
	return windows.UTF16ToString(w)
}

type autorunError struct{ msg string }

func (e *autorunError) Error() string { return e.msg }

// autorunTaskExists asks Task Scheduler for the task (the user it runs as
// may read it without administrator rights).
func autorunTaskExists(sid string) bool {
	if sid == "" {
		return false
	}
	return schtasks("/Query", "/TN", autorunTaskName(sid)) == nil
}

func runEntryExists() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, autorunKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(autorunValue)
	return err == nil
}

func deleteRunEntry() {
	k, err := registry.OpenKey(registry.CURRENT_USER, autorunKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	_ = k.DeleteValue(autorunValue)
}

// autorunEnabled reports whether the program starts at sign-in (task, or
// test1's Run entry).
func autorunEnabled() bool {
	return autorunTaskExists(currentUserSID()) || runEntryExists()
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

// createAutorunTask registers (or replaces) the sign-in task.
func (a *App) createAutorunTask() error {
	sid := a.autorunUser()
	if sid == "" {
		return &autorunError{msg: "无法获取当前用户"}
	}
	exe, args, dir, err := a.autorunTarget()
	if err != nil {
		return err
	}
	x := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>墨雪飘影远程：登录后在托盘运行</Description></RegistrationInfo>
  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>` + sid + `</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>` + sid + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>false</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings><StopOnIdleEnd>false</StopOnIdleEnd><RestartOnIdle>false</RestartOnIdle></IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author"><Exec><Command>` + xmlEscape(exe) + `</Command><Arguments>` + xmlEscape(args) + `</Arguments><WorkingDirectory>` + xmlEscape(dir) + `</WorkingDirectory></Exec></Actions>
</Task>
`
	// Task Scheduler wants the XML file in UTF-16 with a byte order mark.
	u := utf16.Encode([]rune("\uFEFF" + strings.ReplaceAll(x, "\n", "\r\n")))
	b := make([]byte, 0, len(u)*2)
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	f, err := os.CreateTemp("", "mxpy_rd_autostart_*.xml")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return schtasks("/Create", "/TN", autorunTaskName(sid), "/XML", name, "/F")
}

// setAutorun installs the system service and creates the sign-in task, or
// removes both. It needs administrator rights.
func (a *App) setAutorun(on bool) error {
	defer a.refreshHostView()
	if on {
		if e := a.serviceSettingsError(); e != "" {
			return &autorunError{msg: "无法安装系统服务：" + e}
		}
		a.stopForService()
		a.writeServiceSettings()
		cfgPath, _ := filepath.Abs(a.fileCfg.path)
		if _, err := InstallService(cfgPath); err != nil {
			return &autorunError{msg: "安装系统服务失败：" + err.Error()}
		}
		a.logf("系统服务已安装并运行（开机即可在登录界面远程解锁）")
		if err := a.createAutorunTask(); err != nil {
			return &autorunError{msg: "系统服务已安装，但创建登录启动项失败：" + err.Error()}
		}
		deleteRunEntry()
		return nil
	}
	deleteRunEntry()
	sid := a.autorunUser()
	if autorunTaskExists(sid) {
		if err := schtasks("/Delete", "/TN", autorunTaskName(sid), "/F"); err != nil {
			return err
		}
	}
	if service.Query().Installed {
		if err := service.Uninstall(); err != nil {
			return &autorunError{msg: "已删除登录启动项，但卸载系统服务失败：" + err.Error()}
		}
		a.logf("系统服务已卸载")
	}
	return nil
}

// applyAutostartRequest runs the change asked for by the non-elevated copy
// that restarted this one as administrator (-set-autostart on|off).
func (a *App) applyAutostartRequest(want string) {
	on := want == "on"
	if !platform.SelfElevated() {
		a.logf("开机自启动未更改：没有管理员权限")
		return
	}
	if err := a.setAutorun(on); err != nil {
		a.logf("设置开机自启动失败：%v", err)
		return
	}
	if on {
		a.logf("已开启开机自启动：系统服务开机运行（登录界面可远程解锁），登录后程序以管理员权限在托盘运行")
	} else {
		a.logf("已关闭开机自启动（系统服务已卸载，登录启动项已删除）")
	}
}

// refreshAutorun keeps the start command current: an elevated start moves
// test1's Run entry to the task and rewrites an existing task (the portable
// folder may have been moved); without administrator rights only the Run
// entry can be updated.
func (a *App) refreshAutorun() {
	if platform.SelfElevated() {
		hadRun := runEntryExists()
		if hadRun || autorunTaskExists(a.autorunUser()) {
			if err := a.createAutorunTask(); err != nil {
				a.logf("开机自启动：更新计划任务失败：%v", err)
				return
			}
			if hadRun {
				deleteRunEntry()
				a.logf("开机自启动：已改为登录时以管理员权限启动（计划任务）")
			}
		}
		return
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, autorunKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	cur, _, err := k.GetStringValue(autorunValue)
	if err != nil {
		return
	}
	exe, args, _, err := a.autorunTarget()
	if err != nil {
		return
	}
	want := windows.EscapeArg(exe) + " " + args
	if strings.EqualFold(cur, want) {
		return
	}
	if err := k.SetStringValue(autorunValue, want); err == nil {
		a.logf("开机自启动：程序位置已变化，已更新启动项")
	}
}

// autorunToggled runs when the check box is clicked. With administrator
// rights the change is saved with the other settings. Without them it asks
// to restart as administrator: the settings are saved first, and the
// elevated copy makes the change (-set-autostart). Declined, the box flips
// back.
func (a *App) autorunToggled(f *settingsForm) {
	if f.autorunBusy || f.autorun == nil {
		return
	}
	on := f.autorun.Checked()
	if on == f.autorunWas {
		return
	}
	admin := platform.SelfElevated()
	revert := func() {
		f.autorunBusy = true
		f.autorun.SetChecked(!on)
		f.autorunBusy = false
	}
	verb := "开启"
	if !on {
		verb = "关闭"
	}
	if on {
		if e := a.serviceSettingsError(); e != "" {
			revert()
			f.errText.SetText("无法开启开机自启动：" + e)
			return
		}
	}
	var msg string
	if on {
		msg = "开启后：\n· 开机即以系统服务运行被控端，停在登录界面也能远程解锁登录；\n· 登录后本程序以管理员权限在托盘运行，不弹 UAC。\n\n" +
			"访问密码将固定为当前密码，以明文写入配置文件；系统服务权限很高，请使用足够强的密码。"
	} else {
		msg = "关闭后将卸载系统服务并删除登录启动项，开机后停在登录界面时将无法远程解锁。"
	}
	if admin {
		msg += "\n\n点「确定」保存后生效。继续吗？"
	} else {
		msg += "\n\n需要管理员权限：将以管理员身份重新启动本程序，当前设置会先保存，重启后自动" + verb + "。继续吗？"
	}
	var ans int
	if Headless {
		ans = a.msgBox("main", "开机自启动", msg, walk.MsgBoxYesNo|walk.MsgBoxIconQuestion)
	} else {
		ans = walk.MsgBox(f.dlg, "开机自启动", msg, walk.MsgBoxYesNo|walk.MsgBoxIconQuestion)
	}
	if ans != walk.DlgCmdYes {
		revert()
		return
	}
	if admin {
		return // applied with the other settings on 确定
	}
	f.autorunPending = true
	if e := a.applySettings(f); e != "" {
		f.autorunPending = false
		revert()
		f.errText.SetText(e)
		return
	}
	if on {
		// Keep the password shown now: the elevated copy would otherwise
		// make a new random one before fixing it for the service.
		a.writeServiceSettings()
	}
	want := "off"
	if on {
		want = "on"
	}
	// Close the dialog after this click event (see applyAutorunSetting).
	a.mw.Synchronize(func() {
		if a.setSess != nil && a.setSess.dlg == f.dlg {
			a.closeSettingsSession()
		} else {
			f.dlg.Accept()
		}
		extra := []string{"-set-autostart=" + want, "-autostart-sid=" + currentUserSID()}
		if a.hostRunning && !on {
			extra = append(extra, "-host")
		}
		if err := RelaunchElevated(true, extra...); err != nil {
			a.logf("未获得管理员权限，开机自启动未更改：%v", err)
			return
		}
		a.logf("已启动管理员权限的新实例（%s开机自启动），本窗口退出", verb)
		a.mw.Close()
	})
}
