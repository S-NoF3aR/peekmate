package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A sprite pack is a folder holding pack.json and the animated WebP files it
// names. --pack DIR picks one at launch; otherwise the program uses the pack
// compiled in with -tags builtin, or the first folder findPack turns up.
// Coordinates are sprite pixels throughout.

type vec [2]float64

type pack struct {
	Name   string      `json:"name"`
	Width  int         `json:"width"`
	Height int         `json:"height"`
	States []packState `json:"states"` // the first one is shown at launch
	Icon   *iconCrop   `json:"icon,omitempty"`
	Face   *faceRig    `json:"face,omitempty"` // without one the face stays still

	fsys   fs.FS
	source string // "built-in" or the folder's absolute path
}

type packState struct {
	Name  string `json:"name"`
	File  string `json:"file,omitempty"`  // default: name + ".webp"
	Label string `json:"label,omitempty"` // menu text; default: the name, capitalised
}

// iconCrop is the square of the first frame that becomes the tray icon.
type iconCrop struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Size float64 `json:"size"`
}

type faceRig struct {
	GazeOrigin *vec    `json:"gaze_origin,omitempty"` // where the character looks from; default: head centre
	Head       headRig `json:"head"`
	Eyes       *eyeRig `json:"eyes,omitempty"` // without eyes only the head follows the pointer
}

// headRig places the head warp. Everything above neck[1] can turn; the
// effect fades out between the two neck rows so the body stays put.
type headRig struct {
	Center vec `json:"center"`
	Radius vec `json:"radius"`
	Neck   vec `json:"neck"`
}

type eyeRig struct {
	Pivot  vec                  `json:"pivot,omitzero"` // the head bob rotates around this point
	Radius vec                  `json:"radius"`         // horizontal radius of each eye
	Tilt   float64              `json:"tilt"`           // eye angle at rest, radians
	Reach  vec                  `json:"reach,omitzero"` // how far from an eye centre the warp acts
	Shift  vec                  `json:"shift,omitzero"` // how far the pupils move at full gaze
	States map[string]eyeMotion `json:"states"`         // states without an entry keep their eyes still
}

// eyeMotion follows the head motion that is drawn into one state's loop, so
// the pupils stay inside the eyes. It comes in two forms: a track measured
// frame by frame (what peekmate setup writes), or resting centres moved by
// curves of the loop phase (handy for writing by hand).
type eyeMotion struct {
	Lid     float64      `json:"lid"`              // vertical radius of the eyes
	Track   []trackFrame `json:"track,omitempty"`  // one entry per frame
	Centers [2]vec       `json:"centers,omitzero"` // eye centres at rest
	Angle   curve        `json:"angle,omitzero"`   // head roll, radians
	Bob     curve        `json:"bob,omitzero"`     // vertical head offset, pixels
	Drift   curve        `json:"drift,omitzero"`   // horizontal eye offset, pixels
	Blink   curve        `json:"blink,omitzero"`   // 0 open, 1 closed
}

// trackFrame is [left x, left y, right x, right y, roll, blink] for one
// frame: both eye centres, the head roll in radians, and 0 open to 1 closed.
type trackFrame [6]float64

// curve is offset + Σ amp·sin(2π·cycles·phase + shift) + Σ pulses, where a
// pulse [amp, a, b, c, d] rises smoothly over a..b and falls over c..d.
type curve struct {
	Offset float64      `json:"offset,omitempty"`
	Waves  [][3]float64 `json:"waves,omitempty"`
	Pulses [][5]float64 `json:"pulses,omitempty"`
}

func (c curve) at(phase float64) float64 {
	v := c.Offset
	for _, w := range c.Waves {
		v += w[0] * math.Sin(2*math.Pi*w[1]*phase+w[2])
	}
	for _, p := range c.Pulses {
		v += p[0] * smoothstep(p[1], p[2], phase) * (1 - smoothstep(p[3], p[4], phase))
	}
	return v
}

// packDirs lists where a pack is looked for when none is named: sprites/
// beside the executable, then the user's data folder.
func packDirs() []string {
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			dirs = append(dirs, filepath.Join(filepath.Dir(exe), "sprites"))
		}
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		if home, err := os.UserHomeDir(); err == nil {
			data = filepath.Join(home, ".local", "share")
		}
	}
	if data != "" {
		dirs = append(dirs, filepath.Join(data, progName, "pack"))
	}
	return dirs
}

// findPack returns the first of packDirs that holds a pack.json.
func findPack() (string, error) {
	dirs := packDirs()
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "pack.json")); err == nil {
			return dir, nil
		}
	}
	return "", fmt.Errorf("no sprite pack found: pass --pack DIR, or put one in %s",
		strings.Join(dirs, " or "))
}

// loadPack reads the pack in dir. With an empty dir it uses the compiled-in
// pack if there is one, else findPack.
func loadPack(dir string) (*pack, error) {
	p := &pack{source: "built-in"}
	if dir == "" {
		if p.fsys = builtinPack(); p.fsys == nil {
			found, err := findPack()
			if err != nil {
				return nil, err
			}
			dir = found
		}
	}
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		p.fsys, p.source = os.DirFS(abs), abs
	}
	data, err := fs.ReadFile(p.fsys, "pack.json")
	if err != nil {
		return nil, fmt.Errorf("sprite pack %s: %w", p.source, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // a misspelt key should not be ignored silently
	if err := dec.Decode(p); err != nil {
		return nil, fmt.Errorf("sprite pack %s: pack.json: %w", p.source, err)
	}
	if err := p.check(); err != nil {
		return nil, fmt.Errorf("sprite pack %s: %w", p.source, err)
	}
	return p, nil
}

var stateName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

const maxCanvas = 4096

// check validates the manifest and fills in defaults.
func (p *pack) check() error {
	if p.Width <= 0 || p.Height <= 0 || p.Width > maxCanvas || p.Height > maxCanvas {
		return fmt.Errorf("width and height must be between 1 and %d", maxCanvas)
	}
	if len(p.States) == 0 {
		return errors.New("no states")
	}
	seen := map[string]bool{}
	for i := range p.States {
		s := &p.States[i]
		switch {
		case !stateName.MatchString(s.Name):
			return fmt.Errorf("state %q: names use lowercase letters, digits, - and _", s.Name)
		case command(s.Name):
			return fmt.Errorf("state %q: the name is taken by a command", s.Name)
		case seen[s.Name]:
			return fmt.Errorf("state %q appears twice", s.Name)
		}
		seen[s.Name] = true
		if s.File == "" {
			s.File = s.Name + ".webp"
		}
		if !fs.ValidPath(s.File) {
			return fmt.Errorf("state %q: file %q must be a path inside the pack", s.Name, s.File)
		}
		if s.Label == "" {
			s.Label = strings.ToUpper(s.Name[:1]) + s.Name[1:]
		}
	}
	if f := p.Face; f != nil {
		h := f.Head
		if h.Radius[0] <= 0 || h.Radius[1] <= 0 || h.Neck[0] >= h.Neck[1] {
			return errors.New("face.head needs a positive radius and neck rows in increasing order")
		}
		if f.GazeOrigin == nil {
			f.GazeOrigin = &vec{h.Center[0], h.Center[1]}
		}
		if e := f.Eyes; e != nil {
			if e.Radius[0] <= 0 || e.Radius[1] <= 0 {
				return errors.New("face.eyes.radius must be positive")
			}
			// Scale the built-in pack's reach and pupil shift to the eye size.
			scale := max(e.Radius[0], e.Radius[1]) / 14.8
			if e.Reach == (vec{}) {
				e.Reach = vec{19 * scale, 13 * scale}
			}
			if e.Shift == (vec{}) {
				e.Shift = vec{2.65 * scale, 1 * scale}
			}
			for name, m := range e.States {
				if !seen[name] {
					return fmt.Errorf("face.eyes.states: %q is not one of the states", name)
				}
				if m.Lid <= 0 {
					return fmt.Errorf("face.eyes.states.%s: lid must be positive", name)
				}
				if len(m.Track) == 0 && m.Centers == ([2]vec{}) {
					return fmt.Errorf("face.eyes.states.%s: needs a track or centers", name)
				}
				for _, c := range []curve{m.Angle, m.Bob, m.Drift, m.Blink} {
					for _, q := range c.Pulses {
						if q[1] >= q[2] || q[3] >= q[4] {
							return fmt.Errorf("face.eyes.states.%s: a pulse needs a < b and c < d", name)
						}
					}
				}
			}
		}
	}
	if p.Icon == nil {
		p.Icon = p.defaultIcon()
	}
	if p.Icon.Size <= 0 {
		return errors.New("icon.size must be positive")
	}
	return nil
}

// defaultIcon frames the face when there is one, else the top of the canvas.
func (p *pack) defaultIcon() *iconCrop {
	if p.Face == nil {
		side := float64(min(p.Width, p.Height))
		return &iconCrop{(float64(p.Width) - side) / 2, 0, side}
	}
	h := p.Face.Head
	side := 2.7 * max(h.Radius[0], h.Radius[1])
	return &iconCrop{h.Center[0] - side/2, h.Center[1] - side/2, side}
}

func (p *pack) state(name string) (packState, bool) {
	for _, s := range p.States {
		if s.Name == name {
			return s, true
		}
	}
	return packState{}, false
}

// verify opens every animation once, so a broken pack fails at launch rather
// than on the first switch to the broken state.
func (p *pack) verify() error {
	for _, s := range p.States {
		a, err := openAnimation(p, s)
		if err != nil {
			return fmt.Errorf("sprite pack %s: %w", p.source, err)
		}
		frames := len(a.durations)
		a.close()
		if p.Face == nil || p.Face.Eyes == nil {
			continue
		}
		if m := p.Face.Eyes.States[s.Name]; len(m.Track) > 0 && len(m.Track) != frames {
			return fmt.Errorf("sprite pack %s: the eye track for %s has %d frames, the animation %d",
				p.source, s.Name, len(m.Track), frames)
		}
	}
	return nil
}
