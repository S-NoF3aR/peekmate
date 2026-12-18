package main

import "math"

type point struct{ X, Y float64 }
type pose struct{ Head, Eyes point }
type headWeight struct{ turn, tilt, nod, shorten float64 }
type eye struct {
	center                         point
	radius, height, cos, sin, open float64
}

// rig turns a pointer direction into a warped frame for one pack.
type rig struct {
	w, h    int
	bottom  int // rows below this never move
	weights []headWeight
	eyes    *eyeRig
}

func newRig(p *pack) *rig {
	r := &rig{w: p.Width, h: p.Height}
	if p.Face != nil {
		r.weights, r.bottom = headWeights(p.Width, p.Height, p.Face.Head)
		r.eyes = p.Face.Eyes
	}
	return r
}

func smoothstep(lo, hi, x float64) float64 {
	t := min(1., max(0., (x-lo)/(hi-lo)))
	return t * t * (3 - 2*t)
}

// The head warp was designed on the built-in character, whose face is
// centred at (213, 103) with radii 66 and 64. Other faces are mapped onto
// that reference, and the resulting offsets scaled back to their size.
var refCenter, refRadius = vec{213, 103}, vec{66, 64}

// headWeights precomputes how far each pixel above the neck moves for a
// given head turn, falling off towards the neck so the body stays put.
func headWeights(w, h int, head headRig) ([]headWeight, int) {
	bottom := max(0, min(h, int(math.Ceil(head.Neck[1]))+1))
	sx, sy := head.Radius[0]/refRadius[0], head.Radius[1]/refRadius[1]
	weights := make([]headWeight, w*bottom)
	for y := 0; y < bottom; y++ {
		fy := float64(y)
		shoulder := 1 - smoothstep(head.Neck[0], head.Neck[1], fy)
		ry := refCenter[1] + (fy-head.Center[1])/sy
		for x := 0; x < w; x++ {
			rx := refCenter[0] + (float64(x)-head.Center[0])/sx
			dx, dy := (rx-refCenter[0])/refRadius[0], (ry-refCenter[1])/refRadius[1]
			face := math.Exp(-dx*dx - dy*dy)
			weights[y*w+x] = headWeight{
				shoulder * ((164-ry)*.105 + 13*face) * sx, shoulder * (rx - 205) * .092 * sy,
				shoulder * (3.6 + .025*(ry-92) + 6*face) * sy, shoulder * (rx - 211) * .045 * sx,
			}
		}
	}
	return weights, bottom
}

// eyesAt places the eyes on one frame of a state's loop, following the head
// bob and blink drawn into it. ok is false when the state has no eyes.
func (r *rig) eyesAt(state string, phase float64, frame int) (eyes [2]eye, ok bool) {
	if r.eyes == nil {
		return eyes, false
	}
	m, ok := r.eyes.States[state]
	if !ok {
		return eyes, false
	}
	if len(m.Track) > 0 {
		t := m.Track[frame%len(m.Track)]
		es, ec := math.Sincos(r.eyes.Tilt + t[4])
		open := 1 - min(1, max(0, t[5]))
		for i := range eyes {
			eyes[i] = eye{point{t[2*i], t[2*i+1]}, r.eyes.Radius[i], m.Lid, ec, es, open}
		}
		return eyes, true
	}
	angle, bob, drift := m.Angle.at(phase), m.Bob.at(phase), m.Drift.at(phase)
	blink := min(1, max(0, m.Blink.at(phase)))
	pivot := r.eyes.Pivot
	sa, ca := math.Sincos(angle)
	es, ec := math.Sincos(r.eyes.Tilt + angle)
	for i, c := range m.Centers {
		dx, dy := c[0]+drift-pivot[0], c[1]-pivot[1]
		center := point{pivot[0] + ca*dx - sa*dy, pivot[1] + sa*dx + ca*dy + bob}
		eyes[i] = eye{center, r.eyes.Radius[i], m.Lid, ec, es, 1 - blink}
	}
	return eyes, true
}

func (r *rig) eyeSource(x, y float64, eyes *[2]eye, gaze point) (float64, float64) {
	reach, shift := r.eyes.Reach, r.eyes.Shift
	for _, e := range eyes {
		dx, dy := x-e.center.X, y-e.center.Y
		if math.Abs(dx) > reach[0] || math.Abs(dy) > reach[1] || e.open < .15 {
			continue
		}
		u, v := (e.cos*dx+e.sin*dy)/e.radius, (-e.sin*dx+e.cos*dy)/e.height
		w := (1 - smoothstep(.12, 1.15, u*u+v*v)) * e.open
		return x - shift[0]*gaze.X*w, y - shift[1]*gaze.Y*w
	}
	return x, y
}

// Integer interpolation on pairs of packed premultiplied color channels.
func lerpPixel(a, b uint32, t uint32) uint32 {
	const mask = 0x00ff00ff
	s := 256 - t
	lo := (((a&mask)*s + (b&mask)*t) >> 8) & mask
	hi := ((((a>>8)&mask)*s + ((b>>8)&mask)*t) >> 8) & mask
	return lo | (hi << 8)
}

// sample reads src, a w×h canvas, at a fractional position.
func sample(src []uint32, w, h int, x, y float64) uint32 {
	if x < 0 || y < 0 || x > float64(w-1) || y > float64(h-1) {
		return 0
	}
	ix, iy := int(x), int(y)
	tx, ty := uint32((x-float64(ix))*256), uint32((y-float64(iy))*256)
	// On the last row or column the weight of the missing neighbour is zero.
	x1, row, next := min(ix+1, w-1), iy*w, min(iy+1, h-1)*w
	top := lerpPixel(src[row+ix], src[row+x1], tx)
	bottom := lerpPixel(src[next+ix], src[next+x1], tx)
	return lerpPixel(top, bottom, ty)
}

func (r *rig) render(dst, src []uint32, state string, phase float64, frame int, look pose) {
	copy(dst, src)
	if r.weights == nil ||
		max(math.Abs(look.Head.X), math.Abs(look.Head.Y), math.Abs(look.Eyes.X), math.Abs(look.Eyes.Y)) < .008 {
		return
	}
	eyes, hasEyes := r.eyesAt(state, phase, frame)
	// Only pixels near an eye can take the eye warp; skip the test elsewhere.
	lo, hi := point{math.Inf(1), math.Inf(1)}, point{math.Inf(-1), math.Inf(-1)}
	if hasEyes {
		for _, e := range eyes {
			lo = point{min(lo.X, e.center.X-r.eyes.Reach[0]), min(lo.Y, e.center.Y-r.eyes.Reach[1])}
			hi = point{max(hi.X, e.center.X+r.eyes.Reach[0]), max(hi.Y, e.center.Y+r.eyes.Reach[1])}
		}
	}
	ax := math.Abs(look.Head.X)
	for y := 0; y < r.bottom; y++ {
		for x := 0; x < r.w; x++ {
			i := y*r.w + x
			w := r.weights[i]
			sx := float64(x) - w.turn*look.Head.X + w.shorten*ax
			sy := float64(y) - w.tilt*look.Head.X - w.nod*look.Head.Y
			if sx >= lo.X && sx <= hi.X && sy >= lo.Y && sy <= hi.Y {
				sx, sy = r.eyeSource(sx, sy, &eyes, look.Eyes)
			}
			dst[i] = sample(src, r.w, r.h, sx, sy)
		}
	}
}
