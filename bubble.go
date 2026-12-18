package main

import (
	"math"
	"unsafe"
)

// The bubble's measures in logical pixels.
const (
	bubbleRadius = 14.
	bubbleTail   = 12 // height of the tail, and half its width
	bubblePad    = 14 // between the outline and the text
)

// bubble is a click-through window next to the character that shows text.
// It needs X11 (or XWayland), as Wayland lets no program place its windows.
type bubble struct {
	window, label handle
	visible       bool
	below         bool    // under the character, as there is no room above
	tail          float64 // x of the tail's tip inside the window
}

func newBubble(visual handle) *bubble {
	const popup = 1 // GTK_WINDOW_POPUP: no frame, no focus, above other windows
	b := &bubble{window: gtk.WindowNew(popup), label: gtk.LabelNew("")}
	gtk.Title(b.window, title+" speech bubble")
	gtk.SetVisual(b.window, visual)
	gtk.Paintable(b.window, 1)
	gtk.Resizable(b.window, 0) // keeps the window at the size of its text
	gtk.LabelWrap(b.label, 1)
	gtk.LabelWrapMode(b.label, 2) // PANGO_WRAP_WORD_CHAR
	gtk.LabelMaxChars(b.label, 36)
	gtk.LabelAlign(b.label, 0)
	ink := [4]float64{.13, .13, .16, 1}
	gtk.TextColor(b.label, 0, &ink)
	gtk.MarginStart(b.label, bubblePad)
	gtk.MarginEnd(b.label, bubblePad)
	b.setMargins()
	// The tail needs some straight edge between the round corners.
	gtk.SizeRequest(b.label, 44, -1)
	gtk.Add(b.window, b.label)
	gtk.ShowAll(b.label) // GTK reports no size for a hidden label
	signal(b.window, "realize", func(_, _ handle) {
		none := cairo.Region()
		gdk.InputRegion(gtk.NativeWindow(b.window), none, 0, 0)
		cairo.FreeRegion(none)
	})
	// Returning 0 lets GTK draw the label on top.
	signal(b.window, "draw", func(_, ctx, _ handle) int32 { b.paint(ctx); return 0 })
	return b
}

// setMargins leaves room for the tail on the side of the character.
func (b *bubble) setMargins() {
	top, bottom := int32(bubblePad), int32(bubblePad+bubbleTail)
	if b.below {
		top, bottom = bottom, top
	}
	gtk.MarginTop(b.label, top)
	gtk.MarginBottom(b.label, bottom)
}

// paint draws the outline around the text.
func (b *bubble) paint(ctx handle) {
	w, h := float64(gtk.Width(b.window)), float64(gtk.Height(b.window))
	cairo.Save(ctx)
	cairo.Operator(ctx, 1) // CAIRO_OPERATOR_SOURCE
	cairo.Color(ctx, 0, 0, 0, 0)
	cairo.Paint(ctx)
	cairo.Restore(ctx)

	// Half a pixel inside, so the one-pixel outline is sharp.
	const r, t = bubbleRadius, float64(bubbleTail)
	left, right, top, bottom := .5, w-.5, .5, h-t-.5
	if b.below {
		top, bottom = t+.5, h-.5
	}
	cairo.Arc(ctx, left+r, top+r, r, math.Pi, 1.5*math.Pi)
	if b.below {
		cairo.LineTo(ctx, b.tail-t, top)
		cairo.LineTo(ctx, b.tail, .5)
		cairo.LineTo(ctx, b.tail+t, top)
	}
	cairo.Arc(ctx, right-r, top+r, r, 1.5*math.Pi, 2*math.Pi)
	cairo.Arc(ctx, right-r, bottom-r, r, 0, .5*math.Pi)
	if !b.below {
		cairo.LineTo(ctx, b.tail+t, bottom)
		cairo.LineTo(ctx, b.tail, h-.5)
		cairo.LineTo(ctx, b.tail-t, bottom)
	}
	cairo.Arc(ctx, left+r, bottom-r, r, .5*math.Pi, math.Pi)
	cairo.ClosePath(ctx)
	cairo.Color(ctx, 1, 1, 1, .96)
	cairo.FillPreserve(ctx)
	cairo.Color(ctx, .13, .13, .16, .55)
	cairo.LineWidth(ctx, 1)
	cairo.Stroke(ctx)
}

// say shows text in the bubble, or hides the bubble when text is empty.
func (w *overlay) say(text string) {
	b := w.bubble
	if b == nil {
		return
	}
	if text == "" {
		if b.visible {
			gtk.Hide(b.window)
			b.visible = false
		}
		return
	}
	gtk.LabelText(b.label, text)
	b.visible = true
	w.placeBubble()
	gtk.ShowAll(b.window)
	w.placeBubble()
}

// placeBubble puts the bubble over the character's head, or under its feet
// when there is no room above, and keeps it on the screen.
func (w *overlay) placeBubble() {
	b := w.bubble
	native := gtk.NativeWindow(w.window)
	if b == nil || !b.visible || native == 0 {
		return
	}
	var x, y int32
	gdk.Origin(native, &x, &y)
	width, height := gtk.Width(w.window), gtk.Height(w.window)
	var work rectangle
	if monitor := gdk.MonitorAt(gtk.Display(w.window), native); monitor != 0 {
		gdk.Workarea(monitor, &work)
	}
	head := x + width/2
	if w.pack.Face != nil {
		head = x + int32(w.tracker.origin.X*float64(width))
	}
	var size [2]int32 // GtkRequisition: width, height
	gtk.PreferredSize(b.label, 0, &size)
	place, tail, below := placeBubble(rectangle{W: size[0], H: size[1]}, work,
		point{float64(head), float64(y + w.headTop(height))}, y+height)
	b.tail = tail
	if below != b.below {
		b.below = below
		b.setMargins()
	}
	gtk.Move(b.window, place.X, place.Y)
	gtk.Redraw(b.window)
}

// placeBubble finds the place for a bubble of the given size. head is the top
// of the character's head and feet the lower end of its window. tail is where
// the tail points, measured from the bubble's left side.
func placeBubble(size, work rectangle, head point, feet int32) (place rectangle, tail float64, below bool) {
	place = size
	place.X = max(work.X, min(int32(head.X)-size.W/2, work.X+work.W-size.W))
	place.Y = int32(head.Y) - size.H
	if place.Y < work.Y {
		if below = feet+size.H <= work.Y+work.H; below {
			place.Y = feet
		} else {
			place.Y = work.Y
		}
	}
	edge := bubbleRadius + bubbleTail
	tail = max(edge, min(head.X-float64(place.X), float64(size.W)-edge))
	return place, tail, below
}

// headTop returns how far below the window's upper edge the character
// starts, as most sprites have clear rows there.
func (w *overlay) headTop(height int32) int32 {
	pixels := unsafe.Slice(cairo.Pixels(w.surface), len(w.original))
	for i, p := range pixels {
		if p>>31 != 0 {
			return int32(i / w.pack.Width * int(height) / w.pack.Height)
		}
	}
	return 0
}

// newBubbleItem makes the menu item that turns the speech bubble on. It is
// off by default, because only then does the hook pass on Claude's text.
func (w *overlay) newBubbleItem() handle {
	item := gtk.CheckItem("Speech bubble for Claude Code (test)")
	gtk.SetChecked(item, bool32(w.settings.Bubble))
	gtk.Sensitive(item, bool32(w.bubble != nil))
	signal(item, "activate", func(item, _ handle) {
		w.settings.Bubble = gtk.Checked(item) != 0
		w.saveSettings()
		w.followClaude()
	})
	return item
}
