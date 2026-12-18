package main

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	ossignal "os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// peekmate setup DIR serves a page on this machine for building a sprite
// pack: it finds the animations in DIR, lets the user mark the head and
// eyes, tracks the eyes through every frame, previews the result and
// writes DIR/pack.json. The page runs in the user's browser; this side
// decodes frames, tracks, renders previews and saves.

//go:embed setup.html
var setupPage []byte

type setupServer struct {
	dir   string
	token string

	mu       sync.Mutex
	pack     *pack                 // the last manifest that passed validation
	frames   map[string]*stateData // decoded animations, by state file
	backedUp bool
}

type stateData struct {
	frames [][]uint32
	phases []float64
	millis []int
}

func runSetup(args []string) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(os.Stderr, "usage: "+progName+" setup DIR\n\nOpens a page in the browser for building the sprite pack in DIR.")
		return 2
	}
	dir, err := filepath.Abs(args[0])
	if err == nil {
		var info os.FileInfo
		if info, err = os.Stat(dir); err == nil && !info.IsDir() {
			err = fmt.Errorf("%s is not a folder", dir)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := loadNative(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	s := &setupServer{dir: dir, token: hex.EncodeToString(token), frames: map[string]*stateData{}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	host := listener.Addr().String()
	url := "http://" + host + "/" + s.token + "/"
	ctx, stop := ossignal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	srv := &http.Server{Handler: s.routes(host, stop), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	fmt.Printf("Setting up the sprite pack in %s\nOpen %s\nPress Ctrl+C or choose Done on the page to stop.\n", dir, url)
	if err := exec.Command("xdg-open", url).Start(); err != nil {
		fmt.Fprintln(os.Stderr, "Could not open a browser:", err)
	}
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// routes only answers requests that name this server's address and carry
// its token, so other pages in the browser and other users cannot use it.
func (s *setupServer) routes(host string, quit func()) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(setupPage)
	})
	mux.HandleFunc("GET /api/pack", s.handlePack)
	mux.HandleFunc("GET /api/frame", s.handleFrame)
	mux.HandleFunc("POST /api/draft", s.handleDraft)
	mux.HandleFunc("GET /api/render", s.handleRender)
	mux.HandleFunc("POST /api/track", s.handleTrack)
	mux.HandleFunc("POST /api/save", s.handleSave)
	mux.HandleFunc("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		go quit()
	})
	prefix := "/" + s.token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, prefix)
		if r.Host != host || !ok || !strings.HasPrefix(rest, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		r2 := r.Clone(r.Context())
		r2.URL.Path = rest
		mux.ServeHTTP(w, r2)
	})
}

func fail(w http.ResponseWriter, status int, err error) {
	http.Error(w, err.Error(), status)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// handlePack describes the folder: the manifest (pack.json, or a draft made
// from the WebP files when there is none), every WebP with its size and
// frame times, and anything that needs fixing.
func (s *setupServer) handlePack(w http.ResponseWriter, r *http.Request) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	var files []webpFile
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".webp") {
			continue
		}
		f := webpFile{File: e.Name()}
		width, height, millis, err := probeWebP(filepath.Join(s.dir, e.Name()))
		if err != nil {
			f.Problem = err.Error()
		}
		f.Width, f.Height, f.Millis = width, height, millis
		files = append(files, f)
	}
	var manifest json.RawMessage
	var problem string
	if data, err := os.ReadFile(filepath.Join(s.dir, "pack.json")); err == nil {
		manifest = data
		if p, err := loadPack(s.dir); err != nil {
			problem = err.Error()
		} else {
			s.setDraft(p)
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		manifest = s.draftManifest(files)
	} else {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]any{"folder": s.dir, "manifest": manifest, "files": files, "problem": problem})
}

// webpFile describes one WebP in the pack folder.
type webpFile struct {
	File    string `json:"file"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Millis  []int  `json:"millis,omitempty"`
	Problem string `json:"problem,omitempty"`
}

var notName = regexp.MustCompile(`[^a-z0-9_-]+`)

// draftManifest proposes a pack from the WebP files: one state per file, an
// "idle" file first, and the canvas size most of them share.
func (s *setupServer) draftManifest(files []webpFile) json.RawMessage {
	p := pack{Name: filepath.Base(s.dir)}
	sizes := map[[2]int]int{}
	for _, f := range files {
		if f.Problem == "" {
			sizes[[2]int{f.Width, f.Height}]++
		}
	}
	best := 0
	for size, n := range sizes {
		if n > best {
			best, p.Width, p.Height = n, size[0], size[1]
		}
	}
	for _, f := range files {
		if f.Problem != "" || f.Width != p.Width || f.Height != p.Height {
			continue
		}
		base := strings.TrimSuffix(f.File, filepath.Ext(f.File))
		name := strings.Trim(notName.ReplaceAllString(strings.ToLower(base), "-"), "-_")
		if name == "" || command(name) {
			name = "state-" + name
		}
		st := packState{Name: name}
		if f.File != name+".webp" {
			st.File = f.File
		}
		p.States = append(p.States, st)
	}
	sort.SliceStable(p.States, func(i, j int) bool { return p.States[i].Name == "idle" && p.States[j].Name != "idle" })
	data, _ := json.Marshal(p)
	return data
}

// probeWebP reads a WebP's canvas size and frame times without decoding it.
func probeWebP(path string) (int, int, []int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, nil, err
	}
	millis, err := frameDurations(data)
	if err != nil {
		return 0, 0, nil, err
	}
	if len(millis) == 0 {
		return 0, 0, nil, errors.New("not animated: PeekMate needs animated WebP files")
	}
	// VP8X, the extended header every animated WebP has, holds the canvas size.
	if len(data) < 30 || string(data[12:16]) != "VP8X" {
		return 0, 0, nil, errors.New("no VP8X header")
	}
	w := int(data[24]) | int(data[25])<<8 | int(data[26])<<16
	h := int(data[27]) | int(data[28])<<8 | int(data[29])<<16
	return w + 1, h + 1, millis, nil
}

// handleDraft validates the manifest being edited and keeps it for previews.
func (s *setupServer) handleDraft(w http.ResponseWriter, r *http.Request) {
	p, err := s.parseManifest(r.Body)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.setDraft(p)
	writeJSON(w, map[string]any{"ok": true})
}

func (s *setupServer) parseManifest(body io.Reader) (*pack, error) {
	data, err := io.ReadAll(io.LimitReader(body, 16<<20))
	if err != nil {
		return nil, err
	}
	p := &pack{fsys: os.DirFS(s.dir), source: s.dir}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(p); err != nil {
		return nil, err
	}
	if err := p.check(); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *setupServer) setDraft(p *pack) {
	s.mu.Lock()
	s.pack = p
	s.mu.Unlock()
}

// state returns a state's decoded frames, decoding them on first use.
func (s *setupServer) state(name string) (*pack, *stateData, error) {
	s.mu.Lock()
	p := s.pack
	s.mu.Unlock()
	if p == nil {
		return nil, nil, errors.New("no valid manifest yet")
	}
	st, ok := p.state(name)
	if !ok {
		return nil, nil, fmt.Errorf("no state %q", name)
	}
	key := fmt.Sprintf("%s %dx%d", st.File, p.Width, p.Height)
	s.mu.Lock()
	d := s.frames[key]
	s.mu.Unlock()
	if d != nil {
		return p, d, nil
	}
	frames, err := decodeAll(p, st)
	if err != nil {
		return nil, nil, err
	}
	a, err := openAnimation(p, st)
	if err != nil {
		return nil, nil, err
	}
	d = &stateData{frames: frames, millis: a.durations}
	for _, start := range a.starts {
		d.phases = append(d.phases, float64(start)/float64(a.total))
	}
	a.close()
	s.mu.Lock()
	s.frames[key] = d
	s.mu.Unlock()
	return p, d, nil
}

func frameIndex(r *http.Request, d *stateData) (int, error) {
	i, err := strconv.Atoi(r.URL.Query().Get("i"))
	if err != nil || i < 0 || i >= len(d.frames) {
		return 0, fmt.Errorf("frame %q out of range", r.URL.Query().Get("i"))
	}
	return i, nil
}

func (s *setupServer) handleFrame(w http.ResponseWriter, r *http.Request) {
	p, d, err := s.state(r.URL.Query().Get("state"))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	i, err := frameIndex(r, d)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writePNG(w, d.frames[i], p.Width, p.Height)
}

// handleRender draws a frame as the overlay would, looking in a direction.
func (s *setupServer) handleRender(w http.ResponseWriter, r *http.Request) {
	p, d, err := s.state(r.URL.Query().Get("state"))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	i, err := frameIndex(r, d)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	q := r.URL.Query()
	num := func(k string) float64 {
		v, _ := strconv.ParseFloat(q.Get(k), 64)
		return min(1, max(-1, v))
	}
	look := pose{point{num("hx"), num("hy")}, point{num("ex"), num("ey")}}
	dst := make([]uint32, p.Width*p.Height)
	name := q.Get("state")
	if m := p.Face; m != nil && m.Eyes != nil {
		if t := m.Eyes.States[name].Track; len(t) > 0 && len(t) != len(d.frames) {
			fail(w, http.StatusBadRequest, fmt.Errorf("the %s track has %d frames, the animation %d", name, len(t), len(d.frames)))
			return
		}
	}
	newRig(p).render(dst, d.frames[i], name, d.phases[i], i, look)
	writePNG(w, dst, p.Width, p.Height)
}

// writePNG sends premultiplied ARGB pixels, which is what image.RGBA holds.
func writePNG(w http.ResponseWriter, pixels []uint32, width, height int) {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i, px := range pixels {
		copy(img.Pix[4*i:], []byte{byte(px >> 16), byte(px >> 8), byte(px), byte(px >> 24)})
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(buf.Bytes())
}

func (s *setupServer) handleTrack(w http.ResponseWriter, r *http.Request) {
	var req trackRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	p := s.pack
	s.mu.Unlock()
	if p == nil {
		fail(w, http.StatusBadRequest, errors.New("no valid manifest yet"))
		return
	}
	res, err := trackEyes(p, req)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, res)
}

// handleSave checks the manifest against the animations and writes it. The
// pack.json found at the start is kept once as pack.json.bak.
func (s *setupServer) handleSave(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	p, err := s.parseManifest(bytes.NewReader(raw))
	if err == nil {
		err = p.verify()
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	// Write what the page sent, not the validated copy: that one has the
	// defaults filled in, which would then stop following the face.
	var asSent pack
	if err := json.Unmarshal(raw, &asSent); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	data, err := formatManifest(&asSent)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	path := filepath.Join(s.dir, "pack.json")
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.backedUp {
		if old, err := os.ReadFile(path); err == nil {
			if err := os.WriteFile(path+".bak", old, 0o644); err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
		}
		s.backedUp = true
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		fail(w, http.StatusInternalServerError, err)
		return
	}
	s.pack = p
	writeJSON(w, map[string]any{"saved": path})
}

// Arrays of plain numbers go on one line, so a track is one row per frame.
var numberList = regexp.MustCompile(`\[\s*-?[0-9][0-9.eE+-]*(?:,\s*-?[0-9][0-9.eE+-]*)*\s*\]`)
var listSpace = regexp.MustCompile(`\s+`)

func formatManifest(p *pack) ([]byte, error) {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, err
	}
	data = numberList.ReplaceAllFunc(data, func(m []byte) []byte {
		m = listSpace.ReplaceAll(m, nil)
		return bytes.ReplaceAll(m, []byte(","), []byte(", "))
	})
	return append(data, '\n'), nil
}
