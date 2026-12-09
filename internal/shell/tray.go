package shell

import (
	"github.com/egoist/mygo"
)

// createTray builds the tray icon. Left-click toggles the floating
// window; right-click pops the menu (open main window / quit). The
// menu is only installed for the right-click popup so the primary
// click keeps toggling the floating window.
func (s *Shell) createTray() (*mygo.Tray, error) {
	tray, err := mygo.NewTray(mygo.TrayOptions{
		Icon:    trayIcon(),
		ToolTip: "MuseBridge",
	})
	if err != nil {
		return nil, err
	}
	tray.OnClick(s.ToggleMini)
	tray.OnRightClick(func() {
		tray.SetMenu(s.trayMenu())
		defer tray.SetMenu(nil)
		tray.PopUpMenu()
	})
	return tray, nil
}

// trayMenu is the right-click menu: open the window, or quit the app.
// The Quit item carries an explicit Chinese label: the role's default
// label renders as "Exit" on this system.
func (s *Shell) trayMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "打开主窗口",
			Click: func(item *mygo.MenuItem, win *mygo.Window) {
				s.ShowWindow()
			},
		},
		mygo.Separator(),
		{Label: "退出", Role: mygo.RoleQuit},
	})
}
