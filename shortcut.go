package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ebitengine/purego"
)

// The global shortcut goes through the GlobalShortcuts desktop portal, the
// only way to get a system-wide key on Wayland. GNOME, KDE and Hyprland
// implement it; the desktop asks the user to confirm or change the key.
const (
	portalName       = "org.freedesktop.portal.Desktop"
	portalPath       = "/org/freedesktop/portal/desktop"
	shortcutsIface   = "org.freedesktop.portal.GlobalShortcuts"
	shortcutID       = "toggle-click-through"
	preferredTrigger = "CTRL+ALT+O"
)

// globalShortcut owns one portal session. Its callbacks run on the GTK
// thread, from the main loop that dispatches D-Bus signals.
type globalShortcut struct {
	conn    handle
	sender  string // our unique bus name, as it appears in request paths
	session string // portal session path while the shortcut is active
	tokens  int
	pending map[string]func(code uint32, results handle)

	activated func()                          // the key was pressed
	changed   func(trigger string, err error) // bound, or failed to bind
}

// D-Bus signals reach Go through one callback; purego cannot free them.
var (
	activeShortcut *globalShortcut
	portalSignal   handle
)

func newGlobalShortcut(activated func(), changed func(string, error)) *globalShortcut {
	g := &globalShortcut{pending: map[string]func(uint32, handle){}, activated: activated, changed: changed}
	activeShortcut = g
	return g
}

// connect opens a private session-bus connection. The portal identifies a
// host application by the ID it registers before its first portal call,
// and GTK may already have used the shared connection for other portals.
func (g *globalShortcut) connect() error {
	if g.conn != 0 {
		return nil
	}
	var e *gError
	address := gio.BusAddress(2, 0, &e) // G_BUS_TYPE_SESSION
	if address == nil {
		return takeError(e, "no session bus address")
	}
	defer glib.Free(address)
	const flags = 1<<0 | 1<<3 // AUTHENTICATION_CLIENT | MESSAGE_BUS_CONNECTION
	conn := gio.Connect(address, flags, 0, 0, &e)
	if conn == 0 {
		return takeError(e, "could not connect to the session bus")
	}
	g.conn = conn
	g.sender = strings.ReplaceAll(strings.TrimPrefix(goString(gio.UniqueName(conn)), ":"), ".", "_")
	// The portal only accepts an app ID that has an installed desktop file.
	// Older portals lack the registry and identify the app another way.
	if err := installDesktopFile(); err != nil {
		fmt.Fprintln(os.Stderr, "Could not install the desktop file:", err)
	}
	reply, err := g.call("org.freedesktop.host.portal.Registry", "Register", portalPath,
		fmt.Sprintf("('%s', @a{sv} {})", appID))
	switch {
	case err == nil:
		glib.FreeVariant(reply)
	case !strings.Contains(err.Error(), "org.freedesktop.DBus.Error.Unknown"):
		gobject.Unref(conn) // a fresh connection must register first
		g.conn = 0
		return fmt.Errorf("register %s with the desktop portal: %w", appID, err)
	}
	if portalSignal == 0 {
		portalSignal = purego.NewCallback(onPortalSignal)
	}
	for _, s := range [][2]string{
		{"org.freedesktop.portal.Request", "Response"},
		{shortcutsIface, "Activated"},
		{"org.freedesktop.portal.Session", "Closed"},
	} {
		gio.Subscribe(conn, portalName, s[0], s[1], 0, 0, 0, portalSignal, 0, 0)
	}
	return nil
}

// enable binds the shortcut, reusing the key the user confirmed earlier.
// The result arrives later through changed.
func (g *globalShortcut) enable() {
	if err := g.connect(); err != nil {
		g.changed("", err)
		return
	}
	if g.session != "" {
		return
	}
	g.request("CreateSession", func(token string) string {
		return fmt.Sprintf("({'handle_token': <'%s'>, 'session_handle_token': <'%s'>},)", token, g.token())
	}, func(code uint32, results handle) {
		if err := responseError(code); err != nil {
			g.changed("", err)
			return
		}
		v := glib.Lookup(results, "session_handle", 0)
		if v == 0 {
			g.changed("", errors.New("the portal returned no session"))
			return
		}
		g.session = goString(glib.String(v, 0))
		glib.FreeVariant(v)
		g.listOrBind()
	})
}

func (g *globalShortcut) listOrBind() {
	session := g.session
	g.request("ListShortcuts", func(token string) string {
		return fmt.Sprintf("(objectpath '%s', {'handle_token': <'%s'>})", session, token)
	}, func(code uint32, results handle) {
		if trigger, ok := boundTrigger(results); code == 0 && ok {
			g.changed(trigger, nil)
			return
		}
		g.bind()
	})
}

func (g *globalShortcut) bind() {
	session := g.session
	g.request("BindShortcuts", func(token string) string {
		return fmt.Sprintf("(objectpath '%s', [('%s', {'description': <'Toggle click-through on the character'>, "+
			"'preferred_trigger': <'%s'>})], '', {'handle_token': <'%s'>})", session, shortcutID, preferredTrigger, token)
	}, func(code uint32, results handle) {
		if err := responseError(code); err != nil {
			g.disable()
			g.changed("", err)
			return
		}
		trigger, _ := boundTrigger(results)
		g.changed(trigger, nil)
	})
}

// disable closes the session, which releases the key. Answers to requests
// still in flight are ignored.
func (g *globalShortcut) disable() {
	clear(g.pending)
	if g.session == "" {
		return
	}
	if reply, err := g.call("org.freedesktop.portal.Session", "Close", g.session, ""); err == nil {
		glib.FreeVariant(reply)
	}
	g.session = ""
}

func (g *globalShortcut) token() string {
	g.tokens++
	return fmt.Sprintf("%s%d", progName, g.tokens)
}

// request calls a GlobalShortcuts method whose answer comes back as a
// Response signal on a request object named after the handle token.
func (g *globalShortcut) request(method string, args func(token string) string, done func(uint32, handle)) {
	token := g.token()
	reply, err := g.call(shortcutsIface, method, portalPath, args(token))
	if err != nil {
		g.changed("", fmt.Errorf("%s: %w", method, err))
		return
	}
	path := fmt.Sprintf("%s/request/%s/%s", portalPath, g.sender, token)
	// Signals are dispatched from the main loop, never during this call,
	// so the handler is in place before the answer can arrive.
	if child := glib.Child(reply, 0); child != 0 {
		path = goString(glib.String(child, 0))
		glib.FreeVariant(child)
	}
	glib.FreeVariant(reply)
	g.pending[path] = done
}

func (g *globalShortcut) call(iface, method, path, args string) (handle, error) {
	var params handle
	var e *gError
	if args != "" {
		if params = glib.Parse(0, args, 0, 0, &e); params == 0 {
			return 0, takeError(e, "bad portal arguments")
		}
		defer glib.FreeVariant(params)
	}
	reply := gio.CallErr(g.conn, portalName, path, iface, method, params, 0, 0, 5000, 0, &e)
	if reply == 0 {
		return 0, takeError(e, method+" failed")
	}
	return reply, nil
}

func responseError(code uint32) error {
	switch code {
	case 0:
		return nil
	case 1:
		return errors.New("the shortcut was not confirmed")
	}
	return errors.New("the desktop could not set up the shortcut")
}

// boundTrigger finds our shortcut in a ListShortcuts or BindShortcuts result.
func boundTrigger(results handle) (string, bool) {
	list := glib.Lookup(results, "shortcuts", 0)
	if list == 0 {
		return "", false
	}
	defer glib.FreeVariant(list)
	for i := uintptr(0); i < glib.Children(list); i++ {
		item := glib.Child(list, i)
		id, props := glib.Child(item, 0), glib.Child(item, 1)
		found := goString(glib.String(id, 0)) == shortcutID
		trigger := ""
		if v := glib.Lookup(props, "trigger_description", 0); v != 0 {
			trigger = goString(glib.String(v, 0))
			glib.FreeVariant(v)
		}
		glib.FreeVariant(id)
		glib.FreeVariant(props)
		glib.FreeVariant(item)
		if found {
			return trigger, true
		}
	}
	return "", false
}

func onPortalSignal(_ handle, _, path, _, member *byte, params, _ handle) {
	g := activeShortcut
	if g == nil {
		return
	}
	switch goString(member) {
	case "Response":
		done := g.pending[goString(path)]
		if done == nil {
			return
		}
		delete(g.pending, goString(path))
		code, results := glib.Child(params, 0), glib.Child(params, 1)
		done(glib.Uint32(code), results)
		glib.FreeVariant(code)
		glib.FreeVariant(results)
	case "Activated":
		session, id := glib.Child(params, 0), glib.Child(params, 1)
		match := g.session != "" && goString(glib.String(session, 0)) == g.session &&
			goString(glib.String(id, 0)) == shortcutID
		glib.FreeVariant(session)
		glib.FreeVariant(id)
		if match {
			g.activated()
		}
	case "Closed":
		if g.session != "" && goString(path) == g.session {
			g.session = ""
			g.changed("", errors.New("the desktop ended the shortcut session"))
		}
	}
}

// installDesktopFile writes a hidden launcher for this executable under
// ~/.local/share/applications, which is what lets the portal accept appID
// and name the app in its dialog. It is only written when the global
// shortcut is turned on, and rewritten if the executable moved.
func installDesktopFile() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".local", "share")
	}
	dir = filepath.Join(dir, "applications")
	entry := "[Desktop Entry]\nType=Application\nName=" + title +
		"\nComment=Animated character that sits on the desktop\nExec=" + desktopQuote(exe) +
		"\nTerminal=false\nNoDisplay=true\n"
	if cache, err := os.UserCacheDir(); err == nil {
		entry += "Icon=" + filepath.Join(cache, progName, "icons", trayIconName+".png") + "\n"
	}
	path := filepath.Join(dir, appID+".desktop")
	if old, err := os.ReadFile(path); err == nil && string(old) == entry {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(entry), 0o644)
}

// desktopQuote quotes an Exec argument as the Desktop Entry spec asks.
func desktopQuote(s string) string {
	if !strings.ContainsAny(s, " \t\n\"'\\><~|&;$*?#()`=%") {
		return s
	}
	r := strings.NewReplacer(`"`, `\"`, "`", "\\`", `$`, `\$`, `\`, `\\`, "%", "%%")
	return `"` + r.Replace(s) + `"`
}
