package main

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

type cursorSample struct {
	point
	seen time.Time
}
type pointerTracker struct {
	local  point
	origin point // where the character looks from, as a fraction of the window
	inside bool
	look   pose
	tick   time.Time
	mu     sync.RWMutex
	global cursorSample
	moved  atomic.Bool
	cancel context.CancelFunc
}

func (t *pointerTracker) start() {
	t.tick = time.Now()
	sig, dir := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE"), os.Getenv("XDG_RUNTIME_DIR")
	if sig == "" || dir == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	go t.pollHyprland(ctx, filepath.Join(dir, "hypr", sig, ".socket.sock"))
}
func (t *pointerTracker) stop() {
	if t.cancel != nil {
		t.cancel()
	}
}
func request(ctx context.Context, path, query string, dest any) error {
	dialer := net.Dialer{Timeout: 350 * time.Millisecond}
	c, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return err
	}
	defer c.Close()
	if err = c.SetDeadline(time.Now().Add(350 * time.Millisecond)); err != nil {
		return err
	}
	if _, err = io.WriteString(c, "j/"+query); err != nil {
		return err
	}
	return json.NewDecoder(io.LimitReader(c, 8<<20)).Decode(dest)
}

type hyprClient struct {
	PID      int
	Title    string
	At, Size [2]float64
}

func (t *pointerTracker) pollHyprland(ctx context.Context, path string) {
	var window hyprClient
	var nextGeometry time.Time
	var last point
	for ctx.Err() == nil {
		now := time.Now()
		var sample cursorSample
		wait := 600 * time.Millisecond
		var err error
		if t.moved.Swap(false) || window.PID == 0 || now.After(nextGeometry) {
			var clients []hyprClient
			err = request(ctx, path, "clients", &clients)
			window = hyprClient{}
			for _, c := range clients {
				if c.PID == os.Getpid() && c.Title == title && c.Size[0] > 0 && c.Size[1] > 0 {
					window = c
					break
				}
			}
			nextGeometry = now.Add(3 * time.Second)
		}
		if err == nil && window.PID != 0 {
			var mouse point
			err = request(ctx, path, "cursorpos", &mouse)
			if err == nil {
				loc := point{(mouse.X - window.At[0]) / window.Size[0], (mouse.Y - window.At[1]) / window.Size[1]}
				sample = cursorSample{loc, time.Now()}
				wait = 120 * time.Millisecond
				if loc == last {
					wait = 220 * time.Millisecond
				}
				last = loc
			}
		}
		if err != nil {
			window = hyprClient{}
			wait = 1500 * time.Millisecond
		}
		t.mu.Lock()
		t.global = sample
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
func (t *pointerTracker) direction(window handle, x11 bool) (point, bool) {
	t.mu.RLock()
	global := t.global
	t.mu.RUnlock()
	if time.Since(global.seen) < 800*time.Millisecond {
		return global.point, true
	}
	w, h := float64(max(1, gtk.Width(window))), float64(max(1, gtk.Height(window)))
	if x11 {
		native := gtk.NativeWindow(window)
		seat := gdk.Seat(gtk.Display(window))
		if native != 0 && seat != 0 {
			device := gdk.Pointer(seat)
			var x, y float64
			var ox, oy int32
			if device != 0 && gdk.Origin(native, &ox, &oy) != 0 {
				gdk.Position(device, 0, &x, &y)
				return point{(x - float64(ox)) / w, (y - float64(oy)) / h}, true
			}
		}
	}
	return point{t.local.X / w, t.local.Y / h}, t.inside
}
func easePoint(p *point, target point, factor float64) {
	p.X += (target.X - p.X) * factor
	p.Y += (target.Y - p.Y) * factor
}
func (t *pointerTracker) advance(window handle, x11 bool) pose {
	loc, ok := t.direction(window, x11)
	target := point{}
	if ok {
		dx, dy := loc.X-t.origin.X, (loc.Y-t.origin.Y)*1.5
		dist := math.Sqrt(dx*dx + dy*dy + .45*.45)
		target = point{dx / dist, dy / dist}
	}
	now := time.Now()
	dt := min(.25, now.Sub(t.tick).Seconds())
	t.tick = now
	easePoint(&t.look.Eyes, target, -math.Expm1(-dt/.062))
	easePoint(&t.look.Head, target, -math.Expm1(-dt/.17))
	return t.look
}
