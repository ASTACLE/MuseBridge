// Package shell is the MyGo native window shell: window, tray, and
// single-instance lock. It owns no server logic and no file access.
package shell

import (
	"fmt"

	"github.com/egoist/mygo"
)

// Shell owns the main window, the tray icon and the floating
// window (a tray-anchored flyout: click the tray to open, click
// elsewhere to dismiss).
type Shell struct {
	backendURL string
	win        *mygo.Window
	mini       *mygo.Window
	tray       *mygo.Tray
	quitting   bool
}

// New builds a shell that will load the frontend from backendURL.
func New(backendURL string) *Shell {
	return &Shell{backendURL: backendURL}
}

// Ready creates the tray and the main window. It runs on the main thread
// via mygo.App.WhenReady. Closing the window hides it to the tray; only
// the tray menu's Quit (or the OS ending the session) quits the app.
func (s *Shell) Ready() error {
	tray, err := s.createTray()
	if err != nil {
		return fmt.Errorf("create tray icon: %w", err)
	}
	s.tray = tray

	s.win = mygo.NewWindow(mygo.WindowOptions{
		Title:     "MuseBridge",
		Width:     1100,
		Height:    720,
		MinWidth:  420,
		MinHeight: 400,
		Frameless: true,
		URL:       s.backendURL,
		// The page draws its own title bar and drives the window
		// through window.mygo.window, which only trusted pages
		// may call; the loopback backend origin is the app itself.
		Page: mygo.PageOptions{TrustedOrigins: []string{s.backendURL}},
	})
	s.win.OnClose(func(e *mygo.CloseEvent) {
		if !s.quitting {
			e.PreventDefault()
			s.win.Hide()
		}
	})
	// The floating window: anchored to the tray icon, focusable so
	// pressing outside dismisses it (the 3B form Xiaowen picked).
	s.mini = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:      tray,
		Width:     360,
		Height:    480,
		Focusable: true,
		Shadow:    true,
		Hidden:    true,
		URL:       s.backendURL + "?mini=1",
	})
	s.mini.OnClose(func(e *mygo.CloseEvent) {
		if !s.quitting {
			e.PreventDefault()
			s.mini.Hide()
		}
	})
	s.win.Show()
	s.win.Focus()
	return nil
}

// ToggleMini shows or hides the floating window.
func (s *Shell) ToggleMini() {
	if s.mini == nil {
		return
	}
	if s.mini.IsVisible() {
		s.mini.Hide()
		return
	}
	s.mini.Show()
	s.mini.Focus()
}

// HideMini dismisses the floating window.
func (s *Shell) HideMini() {
	if s.mini != nil {
		s.mini.Hide()
	}
}

// ShowWindow brings the main window back from the tray.
func (s *Shell) ShowWindow() {
	if s.win == nil {
		return
	}
	s.HideMini()
	s.win.Show()
	s.win.Focus()
}

// ToggleWindow shows the window when hidden, hides it when visible.
func (s *Shell) ToggleWindow() {
	if s.win == nil {
		return
	}
	if s.win.IsVisible() {
		s.win.Hide()
		return
	}
	s.ShowWindow()
}

// SetQuitting marks that the app is really quitting, so the window's
// OnClose handler lets the close through instead of hiding.
func (s *Shell) SetQuitting(quitting bool) {
	s.quitting = quitting
}

// Cleanup destroys the tray icon. The backend shutdown is owned by main.
func (s *Shell) Cleanup() {
	if s.tray != nil {
		s.tray.Destroy()
	}
}
