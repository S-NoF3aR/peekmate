package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// localPack loads the pack in sprites/. Its art is not in the repository,
// so tests that need it skip where it has not been added.
func localPack(t *testing.T, needArt bool) *pack {
	t.Helper()
	if _, err := os.Stat("sprites/pack.json"); err != nil {
		t.Skip("sprites/pack.json is not present")
	}
	p, err := loadPack("sprites")
	if err != nil {
		t.Fatal(err)
	}
	if needArt {
		for _, s := range p.States {
			if _, err := fs.Stat(p.fsys, s.File); err != nil {
				t.Skipf("the sprite art is not present: %v", err)
			}
		}
	}
	return p
}

func TestBuiltinPack(t *testing.T) {
	p := localPack(t, false)
	var names []string
	for _, s := range p.States {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, ","); got != "idle,thinking,answering" {
		t.Errorf("states: %s", got)
	}
	if p.Face == nil || p.Face.Eyes == nil || len(p.Face.Eyes.States) != 3 {
		t.Error("the built-in pack lost its face rig")
	}
}

func TestSpriteTiming(t *testing.T) {
	p := localPack(t, true)
	for _, s := range p.States {
		data, err := fs.ReadFile(p.fsys, s.File)
		if err != nil {
			t.Fatal(err)
		}
		durations, err := frameDurations(data)
		if err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
		if len(durations) == 0 {
			t.Fatalf("%s: no animation frames", s.Name)
		}
		for i, d := range durations {
			if d < 10 {
				t.Errorf("%s frame %d: duration %d ms", s.Name, i, d)
			}
		}
	}
}

func TestPackValidation(t *testing.T) {
	cases := map[string]string{
		`{"width":10,"height":10,"states":[{"name":"idle"}]}`:                 "",
		`{"width":10,"height":10,"states":[]}`:                                "no states",
		`{"width":0,"height":10,"states":[{"name":"idle"}]}`:                  "width and height",
		`{"width":10,"height":10,"states":[{"name":"Idle"}]}`:                 "lowercase",
		`{"width":10,"height":10,"states":[{"name":"quit"}]}`:                 "taken by a command",
		`{"width":10,"height":10,"states":[{"name":"a"},{"name":"a"}]}`:       "twice",
		`{"width":10,"height":10,"states":[{"name":"a","file":"../x.webp"}]}`: "inside the pack",
		`{"width":10,"height":10,"states":[{"name":"a"}],"colour":1}`:         "unknown field",
		`{"width":10,"height":10,"states":[{"name":"a"}],"face":{"head":{}}}`: "positive radius",
		`{"width":10,"height":10,"states":[{"name":"a"}],"face":{"head":{"radius":[1,1],"neck":[1,2]},` +
			`"eyes":{"radius":[1,1],"states":{"b":{"lid":1}}}}}`: "not one of the states",
		`{"width":10,"height":10,"states":[{"name":"a"}],"face":{"head":{"radius":[1,1],"neck":[1,2]},` +
			`"eyes":{"radius":[1,1],"states":{"a":{"lid":1,"centers":[[1,1],[2,1]],"blink":{"pulses":[[1,0.5,0.5,0.6,0.7]]}}}}}}`: "a < b",
	}
	for manifest, want := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := loadPack(dir)
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", manifest, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: got %v, want an error about %q", manifest, err, want)
		}
	}
}

func TestPackDefaults(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"width":100,"height":200,"states":[{"name":"wave-hello"}],` +
		`"face":{"head":{"center":[50,40],"radius":[20,20],"neck":[60,80]},"eyes":{"radius":[7.4,7.4],"states":{}}}}`
	os.WriteFile(filepath.Join(dir, "pack.json"), []byte(manifest), 0o644)
	p, err := loadPack(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := p.States[0]
	if s.File != "wave-hello.webp" || s.Label != "Wave-hello" {
		t.Errorf("state defaults: %+v", s)
	}
	if *p.Face.GazeOrigin != (vec{50, 40}) {
		t.Errorf("gaze origin %v, want the head centre", *p.Face.GazeOrigin)
	}
	if p.Face.Eyes.Reach != (vec{9.5, 6.5}) {
		t.Errorf("reach %v, want the built-in reach scaled by half", p.Face.Eyes.Reach)
	}
	if p.Icon.Size != 54 || p.Icon.X != 23 || p.Icon.Y != 13 {
		t.Errorf("icon %+v, want a 54px square around the face", *p.Icon)
	}
}

func TestCurve(t *testing.T) {
	c := curve{Offset: 1, Waves: [][3]float64{{2, 1, 0}}, Pulses: [][5]float64{{3, .1, .2, .3, .4}}}
	if got := c.at(0); got != 1 {
		t.Errorf("at 0: %v", got)
	}
	if got := c.at(.25); got < 5.999 || got > 6.001 { // 1 + 2·sin(π/2) + 3
		t.Errorf("at .25: %v", got)
	}
}

func TestParseArgs(t *testing.T) {
	for _, c := range []struct {
		args       []string
		pack, act  string
		shouldFail bool
	}{
		{nil, "", "", false},
		{[]string{"thinking"}, "", "thinking", false},
		{[]string{"--pack", "x", "wave"}, "x", "wave", false},
		{[]string{"--pack=x"}, "x", "", false},
		{[]string{"status"}, "", "status", false},
		{[]string{""}, "", "", true},
		{[]string{"--pack"}, "", "", true},
		{[]string{"--pack", "x", "quit"}, "", "", true},
		{[]string{"idle", "thinking"}, "", "", true},
		{[]string{"--pack", "x", "--pack", "y"}, "", "", true},
	} {
		inv, err := parseArgs(c.args)
		if (err != nil) != c.shouldFail || (!c.shouldFail && (inv.pack != c.pack || inv.action != c.act)) {
			t.Errorf("%q: got %+v, %v", c.args, inv, err)
		}
	}
}

func TestFrameDurationsRejectsBadInput(t *testing.T) {
	for _, data := range [][]byte{
		nil,
		[]byte("RIFF\x00\x00\x00\x00WEBX"),
		[]byte("RIFF\x00\x00\x00\x00WEBPANMF\xff\x00\x00\x00"),
	} {
		if _, err := frameDurations(data); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
}

func TestSampleEdges(t *testing.T) {
	const w, h = 384, 576
	src := make([]uint32, w*h)
	for i := range src {
		src[i] = 0xff000000 | uint32(i&0xff)
	}
	last := w*h - 1
	if got := sample(src, w, h, w-1, h-1); got != src[last] {
		t.Errorf("bottom-right corner: got %#x, want %#x", got, src[last])
	}
	if got := sample(src, w, h, w-1, 0); got != src[w-1] {
		t.Errorf("right edge: got %#x, want %#x", got, src[w-1])
	}
	if got := sample(src, w, h, w-.5, 0); got != 0 {
		t.Errorf("outside the canvas: got %#x, want 0", got)
	}
}
