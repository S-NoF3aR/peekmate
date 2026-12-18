package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"unsafe"
)

type animation struct {
	name      string
	w, h      int // canvas size in pixels
	decoder   handle
	index     int
	durations []int // display time of each frame in milliseconds
	starts    []int // when each frame begins within the loop
	total     int   // loop length in milliseconds
	pinned    runtime.Pinner
}

// frameDurations reads each frame's display time from the ANMF chunks.
// The decoder only reports when a frame ends, which is too late to schedule it.
func frameDurations(data []byte) ([]int, error) {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, errors.New("not a WebP file")
	}
	var durations []int
	for i := 12; i+8 <= len(data); {
		size := int(binary.LittleEndian.Uint32(data[i+4:]))
		body := i + 8
		if size > len(data)-body {
			return nil, errors.New("truncated WebP chunk")
		}
		if string(data[i:i+4]) == "ANMF" {
			if size < 16 {
				return nil, errors.New("short ANMF chunk")
			}
			p := data[body:]
			d := int(p[12]) | int(p[13])<<8 | int(p[14])<<16
			if d < 10 {
				d = 100 // a zero-length frame would spin the timer
			}
			durations = append(durations, d)
		}
		i = body + size + size&1
	}
	return durations, nil
}

// libwebp borrows the file's bytes for the lifetime of the decoder.
func openAnimation(p *pack, state packState) (*animation, error) {
	name := state.Name
	data, err := fs.ReadFile(p.fsys, state.File)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%s: %s is empty", name, state.File)
	}
	durations, err := frameDurations(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	a := &animation{name: name, w: p.Width, h: p.Height, durations: durations, starts: make([]int, len(durations))}
	for i, d := range durations {
		a.starts[i] = a.total
		a.total += d
	}
	a.pinned.Pin(&data[0])
	a.decoder = webp.New(&webpData{&data[0], uintptr(len(data))}, 0, 0x0107)
	if a.decoder == 0 {
		a.pinned.Unpin()
		return nil, fmt.Errorf("could not decode %s", name)
	}
	var info webpInfo
	if webp.Info(a.decoder, &info) == 0 || info.Frames == 0 || int(info.Frames) != len(a.durations) {
		a.close()
		return nil, fmt.Errorf("%s: could not read the frames of %s", name, state.File)
	}
	if int(info.Width) != a.w || int(info.Height) != a.h {
		a.close()
		return nil, fmt.Errorf("%s: %s is %dx%d, but the pack says %dx%d",
			name, state.File, info.Width, info.Height, a.w, a.h)
	}
	return a, nil
}

// current is the index of the frame next returned last.
func (a *animation) current() int { return max(0, a.index-1) }

func (a *animation) close() { webp.Delete(a.decoder); a.pinned.Unpin() }

// With default options the decoder returns a fully composited RGBA canvas.
// phase is the frame's start as a fraction of the loop; delay is how long
// the frame stays on screen, in milliseconds.
func (a *animation) next(dest []uint32) (phase float64, delay uint32, ok bool) {
	if a.index == len(a.durations) {
		webp.Reset(a.decoder)
		a.index = 0
	}
	var frame *byte
	var timestamp int32
	if webp.Next(a.decoder, &frame, &timestamp) == 0 {
		return 0, 0, false
	}
	pixels := unsafe.Slice(frame, a.w*a.h*4)
	for i := range dest {
		p := pixels[4*i : 4*i+4]
		alpha := uint32(p[3])
		r, g, b := uint32(p[0]), uint32(p[1]), uint32(p[2])
		if alpha != 255 {
			r = (r*alpha + 127) / 255
			g = (g*alpha + 127) / 255
			b = (b*alpha + 127) / 255
		}
		dest[i] = alpha<<24 | r<<16 | g<<8 | b
	}
	phase = float64(a.starts[a.index]) / float64(a.total)
	delay = uint32(a.durations[a.index])
	a.index++
	return phase, delay, true
}
