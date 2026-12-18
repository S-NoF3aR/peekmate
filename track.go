package main

import (
	"fmt"
	"math"
	"sort"
)

// Eye tracking measures where the eyes are in every frame of every state,
// so a pack needs no hand-written motion curves. The user marks the eyes on
// the first frame of each state, which should show them open; a state's
// eyes can be drawn quite differently from another's. Each eye's
// surroundings become a template searched for in the state's other frames.
// Where the eye itself stops matching, it is closed: those frames are
// blinks, and the eye positions there are interpolated from the open frames
// around them.

type trackRequest struct {
	Eyes   map[string][2]vec `json:"eyes"`   // eye centres on each state's first frame
	Rest   [2]vec            `json:"rest"`   // for states without marks; also sets the resting roll
	Radius vec               `json:"radius"` // horizontal radius of each eye
	Lid    float64           `json:"lid"`    // vertical radius of the eyes
}

type trackResult struct {
	Tracks map[string][]trackFrame `json:"tracks"`
	Scores map[string][]float64    `json:"scores"` // how badly each frame matched; for display
}

// decodeAll returns every frame of a state, premultiplied ARGB.
func decodeAll(p *pack, s packState) ([][]uint32, error) {
	a, err := openAnimation(p, s)
	if err != nil {
		return nil, err
	}
	defer a.close()
	frames := make([][]uint32, len(a.durations))
	for i := range frames {
		frames[i] = make([]uint32, p.Width*p.Height)
		if _, _, ok := a.next(frames[i]); !ok {
			return nil, fmt.Errorf("%s: could not decode frame %d", s.Name, i)
		}
	}
	return frames, nil
}

type template struct {
	hx, hy int
	pixels []uint32
}

func cut(frame []uint32, w, h int, c vec, hx, hy int) template {
	t := template{hx, hy, make([]uint32, (2*hx+1)*(2*hy+1))}
	cx, cy := int(math.Round(c[0])), int(math.Round(c[1]))
	for y := -hy; y <= hy; y++ {
		for x := -hx; x <= hx; x++ {
			if px, py := cx+x, cy+y; px >= 0 && py >= 0 && px < w && py < h {
				t.pixels[(y+hy)*(2*hx+1)+x+hx] = frame[py*w+px]
			}
		}
	}
	return t
}

// mismatch is the mean squared channel difference between the template and
// the frame with the template centred on (cx, cy).
func (t template) mismatch(frame []uint32, w, h, cx, cy int) float64 {
	var sum, n float64
	for y := -t.hy; y <= t.hy; y++ {
		py := cy + y
		if py < 0 || py >= h {
			continue
		}
		row := t.pixels[(y+t.hy)*(2*t.hx+1):]
		for x := -t.hx; x <= t.hx; x++ {
			px := cx + x
			if px < 0 || px >= w {
				continue
			}
			a, b := row[x+t.hx], frame[py*w+px]
			for shift := 0; shift < 32; shift += 8 {
				d := float64(int(a>>shift&0xff) - int(b>>shift&0xff))
				sum += d * d
			}
			n += 4
		}
	}
	if n == 0 {
		return math.Inf(1)
	}
	return sum / n
}

// find searches around guess, first on a coarse grid and then pixel by pixel,
// and refines the best match to a fraction of a pixel.
func (t template) find(frame []uint32, w, h int, guess vec, reach int) (vec, float64) {
	gx, gy := int(math.Round(guess[0])), int(math.Round(guess[1]))
	bx, by, best := gx, gy, math.Inf(1)
	try := func(x, y int) {
		if s := t.mismatch(frame, w, h, x, y); s < best {
			bx, by, best = x, y, s
		}
	}
	for y := gy - reach; y <= gy+reach; y += 2 {
		for x := gx - reach; x <= gx+reach; x += 2 {
			try(x, y)
		}
	}
	cx, cy := bx, by
	for y := cy - 2; y <= cy+2; y++ {
		for x := cx - 2; x <= cx+2; x++ {
			try(x, y)
		}
	}
	// Fit a parabola through the neighbours on each axis.
	sub := func(lo, mid, hi float64) float64 {
		if d := lo - 2*mid + hi; d > 0 {
			return min(.5, max(-.5, (lo-hi)/(2*d)))
		}
		return 0
	}
	fx := sub(t.mismatch(frame, w, h, bx-1, by), best, t.mismatch(frame, w, h, bx+1, by))
	fy := sub(t.mismatch(frame, w, h, bx, by-1), best, t.mismatch(frame, w, h, bx, by+1))
	return vec{float64(bx) + fx, float64(by) + fy}, best
}

func trackEyes(p *pack, req trackRequest) (*trackResult, error) {
	if req.Radius[0] <= 0 || req.Radius[1] <= 0 || req.Lid <= 0 {
		return nil, fmt.Errorf("mark both eyes with a size first")
	}
	w, h := p.Width, p.Height
	restRoll := math.Atan2(req.Rest[1][1]-req.Rest[0][1], req.Rest[1][0]-req.Rest[0][0])
	reach := int(math.Ceil(max(8, 1.2*max(req.Radius[0], req.Radius[1]))))
	res := &trackResult{Tracks: map[string][]trackFrame{}, Scores: map[string][]float64{}}
	for _, s := range p.States {
		frames, err := decodeAll(p, s)
		if err != nil {
			return nil, err
		}
		marks, ok := req.Eyes[s.Name]
		if !ok {
			marks = req.Rest
		}
		// Each template covers the eye with its lashes and lids around it,
		// which is what makes the position reliable.
		var temps [2]template
		for i := range temps {
			hx := int(math.Ceil(1.4 * req.Radius[i]))
			hy := int(math.Ceil(max(req.Radius[i], 2.5*req.Lid)))
			temps[i] = cut(frames[0], w, h, marks[i], hx, hy)
		}
		ms := make([]measured, len(frames))
		closed := make([]float64, len(frames))
		guess := marks
		for f, frame := range frames {
			var m measured
			for i, t := range temps {
				pos, score := t.find(frame, w, h, guess[i], reach)
				m.eyes[i], m.score = pos, max(m.score, score)
				// Whether the eye is open shows in the eye alone: comparing
				// the whole template would let the skin around it dominate.
				ry := max(1.6*req.Lid, .4*req.Radius[i])
				closed[f] = max(closed[f], t.eyeMismatch(frame, w, h, pos, req.Radius[i], ry))
			}
			ms[f] = m
			guess = m.eyes
		}
		blink := blinks(closed)
		track := make([]trackFrame, len(frames))
		for f, m := range ms {
			eyes := m.eyes
			if blink[f] > .5 {
				eyes = interpolateOpen(ms, blink, f)
			}
			roll := math.Atan2(eyes[1][1]-eyes[0][1], eyes[1][0]-eyes[0][0]) - restRoll
			track[f] = trackFrame{round2(eyes[0][0]), round2(eyes[0][1]), round2(eyes[1][0]), round2(eyes[1][1]),
				round4(roll), round2(blink[f])}
		}
		res.Tracks[s.Name] = track
		res.Scores[s.Name] = closed
	}
	return res, nil
}

// blinks turns how much each frame's eyes differ from the open eyes into
// 0 (open) to 1 (closed). Small changes are expression or shading; a blink
// differs several times more than a typical frame of the same loop.
func blinks(closed []float64) []float64 {
	sorted := append([]float64(nil), closed...)
	sort.Float64s(sorted)
	typical := sorted[len(sorted)/2]
	lo, hi := max(2.5*typical, 300), max(5*typical, 1500)
	n := len(closed)
	raw := make([]float64, n)
	for f, c := range closed {
		raw[f] = min(1, max(0, (c-lo)/(hi-lo)))
	}
	// A weak value only counts as the start or end of a real blink.
	out := make([]float64, n)
	for f, v := range raw {
		if v >= .35 || raw[(f+n-1)%n] >= .5 || raw[(f+1)%n] >= .5 {
			out[f] = v
		}
	}
	return out
}

// eyeMismatch compares only the pixels inside the eye's ellipse.
func (t template) eyeMismatch(frame []uint32, w, h int, c vec, rx, ry float64) float64 {
	cx, cy := int(math.Round(c[0])), int(math.Round(c[1]))
	var sum, n float64
	for y := -t.hy; y <= t.hy; y++ {
		for x := -t.hx; x <= t.hx; x++ {
			u, v := float64(x)/rx, float64(y)/ry
			px, py := cx+x, cy+y
			if u*u+v*v > 1 || px < 0 || py < 0 || px >= w || py >= h {
				continue
			}
			a, b := t.pixels[(y+t.hy)*(2*t.hx+1)+x+t.hx], frame[py*w+px]
			for shift := 0; shift < 32; shift += 8 {
				d := float64(int(a>>shift&0xff) - int(b>>shift&0xff))
				sum += d * d
			}
			n += 4
		}
	}
	if n == 0 {
		return 0
	}
	return sum / n
}

// measured is where the tracker found both eyes on one frame, and how badly
// the worse of the two matched.
type measured struct {
	eyes  [2]vec
	score float64
}

// interpolateOpen estimates the eye positions on frame f from the nearest
// open frames on either side, wrapping around the loop.
func interpolateOpen(ms []measured, blink []float64, f int) [2]vec {
	n := len(ms)
	before, after := -1, -1
	for d := 1; d < n && (before < 0 || after < 0); d++ {
		if before < 0 && blink[(f-d+n)%n] <= .5 {
			before = d
		}
		if after < 0 && blink[(f+d)%n] <= .5 {
			after = d
		}
	}
	if before < 0 || after < 0 {
		return ms[f].eyes
	}
	a, b := ms[(f-before+n)%n].eyes, ms[(f+after)%n].eyes
	t := float64(before) / float64(before+after)
	var out [2]vec
	for i := range out {
		for k := range out[i] {
			out[i][k] = a[i][k] + (b[i][k]-a[i][k])*t
		}
	}
	return out
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*1e4) / 1e4 }
