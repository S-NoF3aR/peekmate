package main

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"
)

// The tray icon is a StatusNotifierItem published through libappindicator.
// KDE, Waybar and most panels show it directly; GNOME needs the
// AppIndicator extension. Without the library the overlay runs without one.
var indicator struct {
	New       func(string, string, int32) handle `sym:"app_indicator_new"`
	Status    func(handle, int32)                `sym:"app_indicator_set_status"`
	Menu      func(handle, handle)               `sym:"app_indicator_set_menu"`
	Title     func(handle, string)               `sym:"app_indicator_set_title"`
	ThemePath func(handle, string)               `sym:"app_indicator_set_icon_theme_path"`
}

var indicatorLoaded error

func loadIndicator() error {
	if indicatorLoaded != nil || indicator.New != nil {
		return indicatorLoaded
	}
	for _, name := range []string{"libayatana-appindicator3.so.1", "libappindicator3.so.1"} {
		if indicatorLoaded = loadLibrary(name, &indicator); indicatorLoaded == nil {
			return nil
		}
	}
	indicator.New = nil
	indicatorLoaded = errors.New("no tray icon: install libayatana-appindicator-gtk3 or libappindicator-gtk3")
	return indicatorLoaded
}

const trayIconName = progName

// writeTrayIcon saves the pack's icon square from the first frame of its
// first state as a PNG and returns the folder to use as the icon theme path.
func writeTrayIcon(p *pack) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, progName, "icons")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	a, err := openAnimation(p, p.States[0])
	if err != nil {
		return "", err
	}
	defer a.close()
	frame := cairo.Image(0, int32(p.Width), int32(p.Height))
	defer cairo.FreeSurface(frame)
	if cairo.Status(frame) != 0 || cairo.Stride(frame) != int32(p.Width*4) {
		return "", errors.New("could not allocate the icon frame")
	}
	cairo.Flush(frame)
	if _, _, ok := a.next(unsafe.Slice(cairo.Pixels(frame), p.Width*p.Height)); !ok {
		return "", errors.New("could not decode the icon frame")
	}
	cairo.Dirty(frame)
	const size = 64
	crop := p.Icon
	icon := cairo.Image(0, size, size)
	defer cairo.FreeSurface(icon)
	ctx := cairo.Context(icon)
	cairo.Scale(ctx, size/crop.Size, size/crop.Size)
	cairo.Source(ctx, frame, -crop.X, -crop.Y)
	cairo.Paint(ctx)
	cairo.FreeContext(ctx)
	if cairo.WritePNG(icon, filepath.Join(dir, trayIconName+".png")) != 0 {
		return "", errors.New("could not write the tray icon")
	}
	return dir, nil
}

// buildTray adds the tray icon and its menu. It is the way back after
// click-through makes the character ignore the mouse.
func (w *overlay) buildTray() error {
	if err := loadIndicator(); err != nil {
		return err
	}
	dir, err := writeTrayIcon(w.pack)
	if err != nil {
		return err
	}
	w.trayMenu = gtk.MenuNew()
	w.trayLock = gtk.CheckItem("Click through character")
	signal(w.trayLock, "activate", func(item, _ handle) {
		if !w.syncing {
			w.setLocked(gtk.Checked(item) != 0)
		}
	})
	gtk.MenuAppend(w.trayMenu, w.trayLock)
	gtk.MenuAppend(w.trayMenu, w.newShortcutItem())
	gtk.MenuAppend(w.trayMenu, gtk.Separator())
	quit := gtk.MenuItem("Quit")
	signal(quit, "activate", func(_, _ handle) { gtk.Destroy(w.window) })
	gtk.MenuAppend(w.trayMenu, quit)
	gtk.ShowAll(w.trayMenu)

	w.tray = indicator.New(progName, trayIconName, 0) // APPLICATION_STATUS
	indicator.ThemePath(w.tray, dir)
	indicator.Title(w.tray, title)
	indicator.Menu(w.tray, w.trayMenu)
	indicator.Status(w.tray, 1) // ACTIVE
	return nil
}

// The menu goes first: the indicator holds a reference to it, so it is still
// alive to destroy here, but may be gone once the indicator is released.
func (w *overlay) closeTray() {
	if w.trayMenu != 0 {
		gtk.Destroy(w.trayMenu)
		w.trayMenu = 0
	}
	if w.tray != 0 {
		indicator.Status(w.tray, 0) // PASSIVE
		gobject.Unref(w.tray)
		w.tray = 0
	}
}
