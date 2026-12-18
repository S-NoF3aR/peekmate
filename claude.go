package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"
)

// claudeHook is the command the Claude Code plugin in claude-plugin/ runs
// on every event of a session.
const claudeHook = "claude-hook"

// The states a session asks for. A pack needs at least the thinking state
// to react; see claudeState.
const (
	claudeThinking  = "thinking"
	claudeAnswering = "answering"
)

const (
	// claudeLinger keeps the answering animation up after a turn ends, as a
	// short reply would otherwise only flash by.
	claudeLinger = 4 * time.Second
	// claudeStale forgets a session that went quiet without saying it ended,
	// for example because its terminal was killed. It has to outlast long
	// tool calls, which send nothing while they run.
	claudeStale = 15 * time.Minute
	// claudeLate is how far behind an event may arrive. Claude Code starts
	// the hooks for the last text and for what follows it about a
	// millisecond apart, so their messages can overtake each other.
	claudeLate = time.Second
)

// claudeEvent holds the fields used from a hook's input. The hook forwards
// only these, so prompts and tool output never leave its process.
type claudeEvent struct {
	Name    string `json:"hook_event_name"`
	Session string `json:"session_id"`
	// Agent is set on events from inside a subagent.
	Agent string `json:"agent_id,omitempty"`
	// Message and Text say what Claude writes. The hook drops them unless
	// the speech bubble is on.
	Message string `json:"message_id,omitempty"`
	Text    string `json:"delta,omitempty"`
}

// claudeSession is what one working session is doing.
type claudeSession struct {
	state string    // "" once the turn is over and nothing lingers
	last  string    // name of its last event
	seen  time.Time // when that arrived
	until time.Time // when to forget it; zero while its turn is running
	cut   bool      // the turn was interrupted or failed, so nothing lingers
}

// claudeTracker turns the events of any number of sessions into the one
// state the character should show.
type claudeTracker map[string]claudeSession

// add records an event that arrived at now.
func (t claudeTracker) add(ev claudeEvent, now time.Time) {
	// A background subagent can outlive the turn that started it, and nothing
	// would mark the session as finished again. The main conversation's own
	// events already cover a turn that waits for a subagent.
	if ev.Session == "" || ev.Agent != "" {
		return
	}
	s := t[ev.Session]
	recent := now.Sub(s.seen) < claudeLate
	over := !s.until.IsZero()
	next := claudeSession{last: ev.Name, seen: now}
	switch ev.Name {
	case "UserPromptSubmit":
		next.state = claudeThinking
	case "PreToolUse", "PostToolBatch":
		if over && recent {
			return
		}
		next.state = claudeThinking
	case "MessageDisplay":
		// No text is written while a tool runs, so this belongs before it.
		if recent && (s.last == "PreToolUse" || over && s.cut) {
			return
		}
		next.state = claudeAnswering
		if over && recent {
			next.last, next.until = s.last, now.Add(claudeLinger)
		}
	// A one-off "claude -p" run ends its session right after the reply.
	case "Stop", "SessionEnd":
		next.cut = s.cut
		next.until = now.Add(claudeLate)
		if s.state == claudeAnswering {
			next.state, next.until = claudeAnswering, now.Add(claudeLinger)
			if over {
				next.until = s.until
			}
		}
	case "StopFailure", "Interrupt":
		next.cut, next.until = true, now.Add(claudeLate)
	// The plugin only sends notifications that wait for the user.
	case "Notification":
		delete(t, ev.Session)
		return
	default:
		return
	}
	t[ev.Session] = next
}

// target returns the state of the session heard from last, or "" when none
// is working, and how long that stays true without another event (0 if for
// good).
func (t claudeTracker) target(now time.Time) (state string, wait time.Duration) {
	var latest time.Time
	for id, s := range t {
		end := s.until
		if end.IsZero() {
			end = s.seen.Add(claudeStale)
		}
		left := end.Sub(now)
		if left <= 0 {
			delete(t, id)
			continue
		}
		if wait == 0 || left < wait {
			wait = left
		}
		if s.state != "" && (state == "" || s.seen.After(latest)) {
			state, latest = s.state, s.seen
		}
	}
	return state, wait
}

// claudeState picks the pack's animation for a state the tracker asks for.
// Without an answering animation the character keeps thinking. ok is false
// when the pack has nothing to show.
func claudeState(p *pack, want string) (name string, ok bool) {
	if want == "" {
		if _, ok := p.state("idle"); ok {
			return "idle", true
		}
		return p.States[0].Name, true
	}
	for _, name := range []string{want, claudeThinking} {
		if _, ok := p.state(name); ok {
			return name, true
		}
	}
	return "", false
}

// claudeSocket is where the running copy listens. The runtime directory is
// private to the user. Without one there is no safe place for the socket.
func claudeSocket() (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	return filepath.Join(dir, progName+"-claude.sock"), nil
}

// claudeListener receives events for the running copy.
type claudeListener struct {
	conn   *net.UnixConn
	path   string
	events chan claudeEvent
	state  atomic.Value // string: the state the character should show
	text   atomic.Value // string: the text for the speech bubble
}

// listenClaude starts listening. changed runs on another goroutine whenever
// the state or the text changes, so it must hand the work to the GTK thread.
func listenClaude(changed func()) (*claudeListener, error) {
	path, err := claudeSocket()
	if err != nil {
		return nil, err
	}
	addr := &net.UnixAddr{Name: path, Net: "unixgram"}
	conn, err := net.ListenUnixgram("unixgram", addr)
	if errors.Is(err, syscall.EADDRINUSE) {
		// A crashed copy leaves its socket file behind. Only a live one
		// accepts a connection.
		if other, dialErr := net.DialUnix("unixgram", nil, addr); dialErr == nil {
			other.Close()
			return nil, fmt.Errorf("another copy is using %s", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		conn, err = net.ListenUnixgram("unixgram", addr)
	}
	if err != nil {
		return nil, err
	}
	l := &claudeListener{conn: conn, path: path, events: make(chan claudeEvent, 16)}
	l.state.Store("")
	l.text.Store("")
	go l.read()
	go l.follow(changed)
	return l, nil
}

// read passes on events until the socket is closed.
func (l *claudeListener) read() {
	defer close(l.events)
	buf := make([]byte, 8*speechKept) // JSON takes up to six bytes for one
	for {
		n, _, err := l.conn.ReadFromUnix(buf)
		if err != nil {
			return
		}
		var ev claudeEvent
		if json.Unmarshal(buf[:n], &ev) == nil {
			l.events <- ev
		}
	}
}

// follow owns the tracker and reports each change of the state or text, also
// those that come from time passing.
func (l *claudeListener) follow(changed func()) {
	tracker, speech := make(claudeTracker), claudeSpeech{}
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-l.events:
			if !ok {
				return
			}
			tracker.add(ev, time.Now())
			speech.add(ev, time.Now())
		case <-timer.C:
		}
		state, wait := tracker.target(time.Now())
		text, read := speech.target(time.Now())
		if wait == 0 || read > 0 && read < wait {
			wait = read
		}
		if wait == 0 {
			wait = time.Hour
		}
		timer.Reset(wait)
		if state != l.state.Load() || text != l.text.Load() {
			l.state.Store(state)
			l.text.Store(text)
			changed()
		}
	}
}

// close stops listening. It is safe on a nil listener.
func (l *claudeListener) close() {
	if l != nil {
		l.conn.Close()
		os.Remove(l.path)
	}
}

// runClaudeHook forwards one Claude Code event from in to the running copy.
// Claude Code waits for this before it goes on, so it loads no GTK, and it
// stays silent whatever happens: a missing character must not disturb the
// session.
func runClaudeHook(in io.Reader) {
	var ev claudeEvent
	if json.NewDecoder(in).Decode(&ev) != nil {
		return
	}
	if s, err := loadSettings(); err != nil || !s.Bubble || ev.Name != "MessageDisplay" {
		ev.Message, ev.Text = "", ""
	}
	ev.Text = lastBytes(ev.Text, speechKept)
	path, err := claudeSocket()
	if err != nil {
		return
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		return // not running
	}
	defer conn.Close()
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	conn.Write(data)
}
