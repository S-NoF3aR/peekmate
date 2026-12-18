// PeekMate, an animated desktop character for Linux. GTK owns the UI thread; the optional Hyprland
// worker only samples the cursor and never calls GTK.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"
)

const usage = `peekmate [--pack DIR] [STATE]
peekmate lock|unlock|status|quit
peekmate setup DIR
peekmate claude-hook
peekmate --version

Launch the character, or control the running copy. STATE is one
of the sprite pack's states. --pack loads a sprite pack folder instead of the built-in one. setup opens
a page in the browser for building the sprite pack in DIR. claude-hook passes a
Claude Code event to the running copy; the Claude Code plugin calls it.
Drag the character to move it. Right-click for animation, size, click-through,
or quit. Launch again to unlock it. Shift + right-click opens the desktop's
window menu where supported. The head and eyes follow available mouse positions.
`

// command reports whether s is a command, as opposed to a state. Commands
// act on a running copy and never open a window.
func command(s string) bool {
	switch s {
	case "lock", "unlock", "status", "quit", "setup", claudeHook:
		return true
	}
	return false
}

type invocation struct {
	pack   string // sprite pack folder; empty for the built-in pack
	action string // a command, a state name, or empty
}

func parseArgs(args []string) (invocation, error) {
	var inv invocation
	packSet := false
	for len(args) > 0 {
		a := args[0]
		switch {
		case a == "--pack" || strings.HasPrefix(a, "--pack="):
			dir, inline := strings.CutPrefix(a, "--pack=")
			if !inline {
				if len(args) < 2 {
					return inv, errors.New("--pack needs a folder")
				}
				dir, args = args[1], args[1:]
			}
			if dir == "" || packSet {
				return inv, errors.New("give --pack one folder")
			}
			inv.pack, packSet = dir, true
		case inv.action == "" && (command(a) || stateName.MatchString(a)):
			inv.action = a
		default:
			return inv, fmt.Errorf("unexpected argument %q", a)
		}
		args = args[1:]
	}
	if packSet && command(inv.action) {
		return inv, fmt.Errorf("--pack cannot be combined with %s", inv.action)
	}
	return inv, nil
}

// arguments turns an invocation back into the argv forwarded to the
// running copy, with the pack folder made absolute.
func (inv invocation) arguments() ([]string, error) {
	var args []string
	if inv.pack != "" {
		abs, err := filepath.Abs(inv.pack)
		if err != nil {
			return nil, err
		}
		args = append(args, "--pack", abs)
	}
	if inv.action != "" {
		args = append(args, inv.action)
	}
	return args, nil
}

// GTK must stay on one OS thread. Locking in init keeps the main goroutine
// on the process's main thread from the start.
func init() { runtime.LockOSThread() }

// progName names the executable, its settings, cache and tray icon.
const progName = "peekmate"

// appID identifies the program on D-Bus, to the desktop portal (which keeps
// the global shortcut under it) and in the desktop file.
const appID = "io.github.S_NoF3aR.PeekMate"

// A read-only status probe must not briefly become the primary application
// while another process is opening its window.
func runningInstance() (bool, error) {
	const sessionBus = 2
	bus := gio.Bus(sessionBus, 0, 0)
	if bus == 0 {
		return false, fmt.Errorf("could not reach the desktop session bus")
	}
	defer gobject.Unref(bus)
	args := glib.Tuple([]handle{glib.StringVariant(appID)}, 1)
	result := gio.Call(bus, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
		"NameHasOwner", args, 0, 0, 2000, 0, 0)
	if result == 0 {
		return false, fmt.Errorf("could not query the desktop session bus")
	}
	defer glib.FreeVariant(result)
	owner := glib.Child(result, 0)
	defer glib.FreeVariant(owner)
	return glib.Boolean(owner) != 0, nil
}

func run(args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Print(usage)
		return 0
	}
	if len(args) == 1 && (args[0] == "-V" || args[0] == "--version") {
		fmt.Println(progName, versionString())
		return 0
	}
	if len(args) > 0 && args[0] == "setup" {
		return runSetup(args[1:])
	}
	if len(args) > 0 && args[0] == claudeHook {
		runClaudeHook(os.Stdin)
		return 0
	}
	inv, err := parseArgs(args)
	if err == nil {
		args, err = inv.arguments()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n\n%s", err, usage)
		return 2
	}
	if os.Getenv("DISPLAY") != "" && os.Getenv("GDK_BACKEND") == "" {
		os.Setenv("GDK_BACKEND", "x11,wayland")
	}
	if err := loadNative(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	glib.SetProgname(progName)
	glib.SetName(title)
	const handlesCommandLine = 1 << 3
	flags := uint32(handlesCommandLine)
	if command(inv.action) {
		running, err := runningInstance()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if !running {
			switch inv.action {
			case "status":
				fmt.Println("stopped")
			case "lock", "unlock":
				fmt.Fprintln(os.Stderr, progName+" is not running")
				return 1
			}
			return 0
		}
		flags |= 1 << 1 // G_APPLICATION_IS_LAUNCHER: forward to the primary.
	}
	app := gtk.AppNew(appID, flags)
	defer gobject.Unref(app)
	var w *overlay
	signal(app, "command-line", func(_, cmdline, _ handle) int32 {
		var argc int32
		argv := gio.Args(cmdline, &argc)
		defer glib.FreeStrings(argv)
		var forwarded []string
		for _, a := range unsafe.Slice(argv, int(argc))[1:] {
			forwarded = append(forwarded, goString(a))
		}
		inv, err := parseArgs(forwarded)
		if err != nil {
			gio.Error(cmdline, "%s", err.Error()+"\n\n"+usage)
			return 2
		}
		action := inv.action
		running := w != nil && w.window != 0
		if !running && (action == "lock" || action == "unlock") {
			gio.Error(cmdline, "%s", progName+" is not running\n")
			return 1
		}
		switch action {
		case "status":
			msg := "stopped"
			if w != nil && w.window != 0 {
				mode := "draggable"
				if w.locked {
					mode = "click-through"
				}
				msg = w.anim.name + " / " + mode
			}
			gio.Print(cmdline, "%s", msg+"\n")
			return 0
		case "quit":
			if w != nil && w.window != 0 {
				gtk.Destroy(w.window)
			}
			return 0
		}
		isState := action != "" && !command(action)
		if running && inv.pack != "" && inv.pack != w.pack.source {
			gio.Error(cmdline, "%s", fmt.Sprintf("already running with the sprite pack %s; quit it first\n", w.pack.source))
			return 1
		}
		if !running {
			var err error
			w, err = launch(app, inv)
			if err != nil {
				gio.Error(cmdline, "%s", err.Error()+"\n")
				return 1
			}
		}
		if isState {
			if err := w.setState(action); err != nil {
				gio.Error(cmdline, "%s", err.Error()+"\n")
				return 1
			}
		} else {
			w.setLocked(action == "lock")
		}
		return 0
	})
	// GLib may inspect argv throughout g_application_run.
	argv := make([]*byte, 0, len(args)+2)
	var pins runtime.Pinner
	defer pins.Unpin()
	for _, s := range append([]string{progName}, args...) {
		bytes := append([]byte(s), 0)
		pins.Pin(&bytes[0])
		argv = append(argv, &bytes[0])
	}
	argv = append(argv, nil)
	pins.Pin(&argv[0])
	return int(gio.Run(app, int32(len(argv)-1), argv))
}

// launch loads the sprite pack and opens the window in the requested state,
// or the pack's first state.
func launch(app handle, inv invocation) (*overlay, error) {
	p, err := loadPack(inv.pack)
	if err != nil {
		return nil, err
	}
	if err := p.verify(); err != nil {
		return nil, err
	}
	initial := p.States[0]
	if inv.action != "" && !command(inv.action) {
		var ok bool
		if initial, ok = p.state(inv.action); !ok {
			names := make([]string, len(p.States))
			for i, s := range p.States {
				names[i] = s.Name
			}
			return nil, fmt.Errorf("the %s pack has no %q state; it has %s",
				p.Name, inv.action, strings.Join(names, ", "))
		}
	}
	return newOverlay(app, p, initial)
}

func main() { os.Exit(run(os.Args[1:])) }
