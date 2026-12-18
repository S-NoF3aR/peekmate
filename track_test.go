package main

import (
	"math"
	"testing"
)

// The built-in pack was rigged by hand with motion curves. Tracking its
// animations from nothing but the eye marks on each first frame must agree
// with that rig: same eye positions, same blinks.
func TestTrackMatchesHandRig(t *testing.T) {
	p := localPack(t, true)
	if err := loadNative(); err != nil {
		t.Skip(err)
	}
	r := newRig(p)
	marks := map[string][2]vec{}
	for _, s := range p.States {
		e, _ := r.eyesAt(s.Name, 0, 0)
		marks[s.Name] = [2]vec{{e[0].center.X, e[0].center.Y}, {e[1].center.X, e[1].center.Y}}
	}
	res, err := trackEyes(p, trackRequest{Eyes: marks, Rest: marks["idle"], Radius: p.Face.Eyes.Radius, Lid: 3.6})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.States {
		a, err := openAnimation(p, s)
		if err != nil {
			t.Fatal(err)
		}
		starts, total := a.starts, a.total
		a.close()
		var worst float64
		for f, tr := range res.Tracks[s.Name] {
			m, _ := r.eyesAt(s.Name, float64(starts[f])/float64(total), 0)
			// Frames where the eye opens or closes are a matter of judgement;
			// only a clear disagreement counts.
			if hand := 1 - m[0].open; math.Abs(hand-tr[5]) > .5 {
				t.Errorf("%s frame %d: hand rig blink %.2f, tracked %.2f", s.Name, f, hand, tr[5])
			}
			if m[0].open < 1 || tr[5] > 0 {
				continue
			}
			for i := range 2 {
				worst = max(worst, math.Hypot(tr[2*i]-m[i].center.X, tr[2*i+1]-m[i].center.Y))
			}
		}
		if worst > 1.5 {
			t.Errorf("%s: tracked eyes up to %.2f px from the hand rig", s.Name, worst)
		}
	}
}
