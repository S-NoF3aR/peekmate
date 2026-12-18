package main

import (
	"fmt"
	"os"
	"unsafe"

	"github.com/ebitengine/purego"
)

const title = "PeekMate"

var sizes = []struct {
	label  string
	height int32
}{{"Small", 216}, {"Medium", 324}, {"Large", 480}}

type overlay struct {
	window, menu, surface, hitRegion handle
	x11, locked                      bool
	size                             int32
	timer, interval                  uint32
	tick                             handle // the timer callback, made once
	pack                             *pack
	rig                              *rig
	anim                             *animation
	original                         []uint32
	tracker                          pointerTracker
	stateItems                       map[string]handle
	sizeItems                        map[int32]handle

	tray, trayMenu, trayLock handle   // tray icon, when the desktop has one
	settings                 settings // saved choices
	shortcut                 *globalShortcut
	shortcutItems            []handle // the check item in each menu
	syncing                  bool     // set while menus are updated from code
	claude                   *claudeListener
	followed                 string  // the state last taken over from Claude Code
	bubble                   *bubble // nil where windows cannot be placed
}

func newOverlay(app handle, p *pack, state packState) (*overlay, error) {
	anim, err := openAnimation(p, state)
	if err != nil {
		return nil, err
	}
	// frame() writes straight into the pixels, assuming unpadded ARGB32 rows.
	surface := cairo.Image(0, int32(p.Width), int32(p.Height)) // CAIRO_FORMAT_ARGB32
	if cairo.Status(surface) != 0 || cairo.Stride(surface) != int32(p.Width*4) {
		cairo.FreeSurface(surface)
		anim.close()
		return nil, fmt.Errorf("could not allocate a %dx%d drawing surface", p.Width, p.Height)
	}
	win := gtk.WindowNew(0)
	screen := gtk.Screen(win)
	visual := gdk.RGBAVisual(screen)
	if visual == 0 || gdk.Composited(screen) == 0 {
		gtk.Destroy(win)
		cairo.FreeSurface(surface)
		anim.close()
		return nil, fmt.Errorf("this window needs a composited desktop with transparency")
	}
	w := &overlay{window: win, pack: p, rig: newRig(p), anim: anim, size: 324, surface: surface,
		original:   make([]uint32, p.Width*p.Height),
		stateItems: make(map[string]handle), sizeItems: make(map[int32]handle)}
	display := gtk.Display(win)
	w.x11 = gobject.IsA(display, gdk.X11Type()) != 0
	gtk.SetApp(win, app)
	gtk.Title(win, title)
	gtk.SetVisual(win, visual)
	gtk.Decorated(win, 0)
	gtk.Resizable(win, 0)
	gtk.FocusOnMap(win, 0)
	gtk.AcceptFocus(win, 0)
	gtk.SkipTaskbar(win, 1)
	gtk.SkipPager(win, 1)
	gtk.KeepAbove(win, 1)
	gtk.Paintable(win, 1)
	// GDK pointer motion, button press, enter and leave event masks.
	gtk.AddEvents(win, 1<<2|1<<8|1<<12|1<<13)
	if f := p.Face; f != nil {
		w.tracker.origin = point{f.GazeOrigin[0] / float64(p.Width), f.GazeOrigin[1] / float64(p.Height)}
	}
	w.tracker.start()
	signal(win, "draw", func(_, ctx, _ handle) int32 { w.paint(ctx); return 1 })
	signal(win, "size-allocate", func(_, _, _ handle) { w.updateHitArea(); w.placeBubble() })
	signal(win, "map-event", func(_, _, _ handle) int32 { w.updateHitArea(); return 0 })
	signal(win, "configure-event", func(_, _, _ handle) int32 {
		w.tracker.moved.Store(true)
		w.placeBubble()
		return 0
	})
	motion := func(_, event, _ handle) int32 {
		w.tracker.inside = gdk.Coords(event, &w.tracker.local.X, &w.tracker.local.Y) != 0
		return 0
	}
	signal(win, "motion-notify-event", motion)
	signal(win, "enter-notify-event", motion)
	signal(win, "leave-notify-event", func(_, _, _ handle) int32 { w.tracker.inside = false; return 0 })
	signal(win, "button-press-event", w.buttonPress)
	signal(win, "destroy", func(_, _ handle) { w.close() })
	if w.settings, err = loadSettings(); err != nil {
		fmt.Fprintln(os.Stderr, "Could not read settings, using defaults:", err)
	}
	w.shortcut = newGlobalShortcut(func() { w.setLocked(!w.locked) }, w.shortcutChanged)
	if w.x11 {
		w.bubble = newBubble(visual)
		// GTK sometimes reopens a hidden window where it was before, so place
		// it once more when it is really on the screen.
		signal(w.bubble.window, "map-event", func(_, _, _ handle) int32 { w.placeBubble(); return 0 })
	}
	w.buildMenu()
	if err := w.buildTray(); err != nil {
		fmt.Fprintln(os.Stderr, "No tray icon:", err)
	}
	w.resize(w.size)
	if w.x11 {
		monitor := gdk.PrimaryMonitor(display)
		if monitor == 0 {
			monitor = gdk.Monitor(display, 0)
		}
		if monitor != 0 {
			var work rectangle
			gdk.Workarea(monitor, &work)
			gtk.Move(win, work.X+max(0, work.W-w.widthFor(w.size)-32), work.Y+max(0, work.H-w.size-32))
		}
	}
	delay, ok := w.frame()
	if !ok {
		gtk.Destroy(win)
		return nil, fmt.Errorf("could not read the first frame of %s", state)
	}
	gtk.ShowAll(win)
	w.tick = purego.NewCallback(func(_ handle) int32 { return w.onTimer() })
	w.schedule(delay)
	w.syncShortcut(w.settings.Shortcut, "")
	if w.settings.Shortcut {
		w.shortcut.enable()
	}
	if err := w.watchClaude(); err != nil {
		fmt.Fprintln(os.Stderr, "Not following Claude Code:", err)
	}
	return w, nil
}

// schedule shows the next frame after delay milliseconds.
func (w *overlay) schedule(delay uint32) {
	if w.timer != 0 {
		glib.RemoveSource(w.timer)
	}
	w.timer, w.interval = glib.Timeout(delay, w.tick, 0), delay
}

// onTimer keeps the running GLib timeout while frame lengths stay the same,
// and replaces it when the next frame should stay up for a different time.
func (w *overlay) onTimer() int32 {
	delay, ok := w.frame()
	if !ok {
		fmt.Fprintln(os.Stderr, "Could not decode an animation frame.")
		w.timer = 0 // returning 0 removes this source
		gtk.Destroy(w.window)
		return 0
	}
	if delay == w.interval {
		return 1
	}
	w.timer = 0 // returning 0 removes this source
	w.schedule(delay)
	return 0
}

// followClaude shows what the Claude Code sessions are doing. It changes the
// animation only when that changes, so a state picked by hand stays until then.
func (w *overlay) followClaude() {
	if w.window == 0 || w.claude == nil {
		return
	}
	want, text := w.claude.state.Load().(string), ""
	if w.bubble != nil && w.settings.Bubble {
		text = w.claude.text.Load().(string)
	}
	if text != "" {
		// The text stays up to be read while Claude already works on, and
		// the character should look like the one saying it.
		want = claudeAnswering
	}
	if want != w.followed {
		w.followed = want
		if state, ok := claudeState(w.pack, want); ok {
			if err := w.setState(state); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
	}
	w.say(text)
}

// watchClaude starts following Claude Code. The callback is made once, as
// purego never frees one. g_timeout_add may be called from any thread; the
// callback then runs on the GTK thread.
func (w *overlay) watchClaude() (err error) {
	apply := purego.NewCallback(func(_ handle) int32 { w.followClaude(); return 0 })
	w.claude, err = listenClaude(func() { glib.Timeout(0, apply, 0) })
	return err
}

func (w *overlay) close() {
	w.claude.close()
	if w.bubble != nil {
		gtk.Destroy(w.bubble.window)
		w.bubble = nil
	}
	w.tracker.stop()
	w.shortcut.disable()
	w.closeTray()
	if w.timer != 0 {
		glib.RemoveSource(w.timer)
		w.timer = 0
	}
	if w.menu != 0 {
		gtk.Destroy(w.menu)
		w.menu = 0
	}
	if w.hitRegion != 0 {
		cairo.FreeRegion(w.hitRegion)
		w.hitRegion = 0
	}
	if w.surface != 0 {
		cairo.FreeSurface(w.surface)
		w.surface = 0
	}
	w.anim.close()
	w.window = 0
}

// frame draws the next animation frame and returns how long it should stay
// on screen, in milliseconds.
func (w *overlay) frame() (delay uint32, ok bool) {
	phase, delay, ok := w.anim.next(w.original)
	if !ok {
		return 0, false
	}
	look := w.tracker.advance(w.window, w.x11)
	cairo.Flush(w.surface)
	dst := unsafe.Slice(cairo.Pixels(w.surface), len(w.original))
	w.rig.render(dst, w.original, w.anim.name, phase, w.anim.current(), look)
	cairo.Dirty(w.surface)
	w.updateHitArea() // every loop moves the outline a little
	gtk.Redraw(w.window)
	return delay, true
}

// Painting with SOURCE copies clear pixels as well as the character.
func (w *overlay) paint(ctx handle) {
	cairo.Save(ctx)
	cairo.Operator(ctx, 1) // CAIRO_OPERATOR_SOURCE
	cairo.Scale(ctx, float64(gtk.Width(w.window))/float64(w.pack.Width),
		float64(gtk.Height(w.window))/float64(w.pack.Height))
	cairo.Source(ctx, w.surface, 0, 0)
	cairo.Paint(ctx)
	cairo.Restore(ctx)
}

func (w *overlay) updateHitArea() {
	native := gtk.NativeWindow(w.window)
	if native == 0 || w.surface == 0 {
		return
	}
	var region handle
	if w.locked {
		region = cairo.Region()
	} else {
		pixels := unsafe.Slice(cairo.Pixels(w.surface), len(w.original))
		region = outlineRegion(pixels, w.pack.Width, w.pack.Height,
			max(1, gtk.Width(w.window)), max(1, gtk.Height(w.window)))
	}
	if w.hitRegion != 0 && cairo.EqualRegion(w.hitRegion, region) != 0 {
		cairo.FreeRegion(region)
		return
	}
	gdk.InputRegion(native, region, 0, 0)
	if w.hitRegion != 0 {
		cairo.FreeRegion(w.hitRegion)
	}
	w.hitRegion = region
}

// outlineRegion builds the input region straight from the sprite's pixels,
// sampling the nearest sprite pixel for each window pixel. Pixels at least
// half opaque belong to the character, the same rule GDK uses. Handing Cairo
// the whole rectangle list at once is much cheaper than painting a scaled
// copy and converting it with gdk_cairo_region_create_from_surface.
func outlineRegion(pixels []uint32, cw, ch int, w, h int32) handle {
	columns := make([]int, w)
	for x := range columns {
		columns[x] = int((float64(x) + .5) * float64(cw) / float64(w))
	}
	var rects []rectangle
	for y := int32(0); y < h; y++ {
		sy := int((float64(y) + .5) * float64(ch) / float64(h))
		row := pixels[sy*cw : (sy+1)*cw]
		start := int32(-1)
		for x := int32(0); x <= w; x++ {
			opaque := x < w && row[columns[x]]>>31 != 0
			switch {
			case opaque && start < 0:
				start = x
			case !opaque && start >= 0:
				rects = append(rects, rectangle{start, y, x - start, 1})
				start = -1
			}
		}
	}
	if len(rects) == 0 {
		return cairo.Region()
	}
	return cairo.RegionRects(&rects[0], int32(len(rects)))
}

func (w *overlay) setLocked(locked bool) {
	w.locked = locked
	w.updateHitArea()
	if w.trayLock != 0 {
		w.syncing = true
		gtk.SetChecked(w.trayLock, bool32(locked))
		w.syncing = false
	}
}

// newShortcutItem makes a "Global shortcut" check item. Every menu gets one,
// and they all show the same state.
func (w *overlay) newShortcutItem() handle {
	item := gtk.CheckItem("Global shortcut")
	signal(item, "activate", func(item, _ handle) {
		if w.syncing {
			return
		}
		on := gtk.Checked(item) != 0
		w.settings.Shortcut = on
		w.saveSettings()
		w.syncShortcut(on, "")
		if on {
			w.shortcut.enable()
		} else {
			w.shortcut.disable()
		}
	})
	w.shortcutItems = append(w.shortcutItems, item)
	return item
}

// saveSettings saves the choices made in the menus. They also hold without
// being saved, until PeekMate quits.
func (w *overlay) saveSettings() {
	if err := w.settings.save(); err != nil {
		fmt.Fprintln(os.Stderr, "Could not save settings:", err)
	}
}

// shortcutChanged reports the portal's answer. A failure leaves the saved
// setting alone, so a portal that is briefly unavailable at login does not
// turn the shortcut off for good; choosing the item again retries.
func (w *overlay) shortcutChanged(trigger string, err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "Global shortcut unavailable:", err)
		w.syncShortcut(false, "unavailable")
		return
	}
	if trigger == "" {
		trigger = "on"
	}
	w.syncShortcut(true, trigger)
}

// syncShortcut shows the shortcut state in every menu. note is the bound
// key, or why there is none; empty while the desktop has not answered.
func (w *overlay) syncShortcut(on bool, note string) {
	label := "Global shortcut (toggles click-through)"
	switch {
	case note != "":
		label = "Global shortcut: " + note
	case on:
		label = "Global shortcut: waiting for the desktop…"
	}
	w.syncing = true
	for _, item := range w.shortcutItems {
		gtk.SetLabel(item, label)
		gtk.SetChecked(item, bool32(on))
	}
	w.syncing = false
}

func bool32(b bool) int32 {
	if b {
		return 1
	}
	return 0
}
func (w *overlay) setState(state string) error {
	if state == w.anim.name {
		return nil
	}
	ps, ok := w.pack.state(state)
	if !ok {
		return fmt.Errorf("the %s pack has no %q state", w.pack.Name, state)
	}
	next, err := openAnimation(w.pack, ps)
	if err != nil {
		return err
	}
	previous := w.anim
	w.anim = next
	delay, ok := w.frame()
	if !ok {
		w.anim = previous
		next.close()
		return fmt.Errorf("could not read the first frame of %s", state)
	}
	previous.close()
	if w.timer != 0 {
		w.schedule(delay) // time the new first frame from now
	}
	gtk.SetChecked(w.stateItems[state], 1)
	return nil
}

// resize sets the window height; the width keeps the pack's proportions.
func (w *overlay) resize(h int32) {
	w.size = h
	gtk.SizeRequest(w.window, w.widthFor(h), h)
	gtk.Resize(w.window, w.widthFor(h), h)
	gtk.SetChecked(w.sizeItems[h], 1)
}

func (w *overlay) widthFor(h int32) int32 {
	return max(1, int32(int64(h)*int64(w.pack.Width)/int64(w.pack.Height)))
}

func (w *overlay) buttonPress(_, event, _ handle) int32 {
	if gdk.EventType(event) != 4 {
		return 0
	} // GDK_BUTTON_PRESS
	var button, mods uint32
	gdk.Button(event, &button)
	gdk.Modifiers(event, &mods)
	switch button {
	case 1:
		var x, y float64
		gdk.RootCoords(event, &x, &y)
		gtk.BeginMove(w.window, 1, int32(x), int32(y), gdk.EventTime(event))
	case 3:
		if mods&1 != 0 && gdk.WindowMenu(gtk.NativeWindow(w.window), event) != 0 {
			return 1
		}
		gtk.Popup(w.menu, event)
	default:
		return 0
	}
	return 1
}

func (w *overlay) buildMenu() {
	w.menu = gtk.MenuNew()
	gtk.MenuAttach(w.menu, w.window, 0)
	var group handle
	for _, state := range w.pack.States {
		item := gtk.RadioItem(group, state.Label)
		group = item
		w.stateItems[state.Name] = item
		gtk.MenuAppend(w.menu, item)
	}
	gtk.SetChecked(w.stateItems[w.anim.name], 1)
	// These closures capture the loop variables, which relies on the
	// per-iteration loop variables of Go 1.22 and later (go.mod requires 1.25).
	for state, item := range w.stateItems {
		signal(item, "activate", func(item, _ handle) {
			if gtk.Checked(item) != 0 {
				if err := w.setState(state); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
			}
		})
	}
	gtk.MenuAppend(w.menu, gtk.Separator())
	sizeMenu := gtk.MenuNew()
	sub := gtk.MenuItem("Size")
	gtk.Submenu(sub, sizeMenu)
	gtk.MenuAppend(w.menu, sub)
	group = 0
	for _, size := range sizes {
		item := gtk.RadioItem(group, size.label)
		group = item
		w.sizeItems[size.height] = item
		gtk.MenuAppend(sizeMenu, item)
	}
	gtk.SetChecked(w.sizeItems[w.size], 1)
	for h, item := range w.sizeItems {
		signal(item, "activate", func(it, _ handle) {
			if gtk.Checked(it) != 0 && w.size != h {
				w.resize(h)
			}
		})
	}
	lock := gtk.MenuItem("Click through character")
	gtk.MenuAppend(w.menu, lock)
	signal(lock, "activate", func(_, _ handle) { w.setLocked(true) })
	gtk.MenuAppend(w.menu, w.newShortcutItem())
	gtk.MenuAppend(w.menu, w.newBubbleItem())
	gtk.MenuAppend(w.menu, gtk.Separator())
	quit := gtk.MenuItem("Quit")
	gtk.MenuAppend(w.menu, quit)
	signal(quit, "activate", func(_, _ handle) { gtk.Destroy(w.window) })
	gtk.ShowAll(w.menu)
}
