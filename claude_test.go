package main

import (
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

// TestClaudeTracker plays event sequences and checks the state after each.
func TestClaudeTracker(t *testing.T) {
	type step struct {
		after   time.Duration // since the previous step
		event   string        // "" only lets time pass
		session string
		agent   string
		want    string
	}
	tests := map[string][]step{
		"turn": {
			{0, "UserPromptSubmit", "a", "", "thinking"},
			{time.Second, "MessageDisplay", "a", "", "answering"},
			{time.Second, "PreToolUse", "a", "", "thinking"},
			{time.Second, "PostToolBatch", "a", "", "thinking"},
			{time.Second, "MessageDisplay", "a", "", "answering"},
			{0, "Stop", "a", "", "answering"},
			{claudeLinger - 1, "", "", "", "answering"},
			{1, "", "", "", ""},
		},
		"no reply": {
			{0, "UserPromptSubmit", "a", "", "thinking"},
			{0, "Stop", "a", "", ""},
		},
		"new prompt during the linger": {
			{0, "MessageDisplay", "a", "", "answering"},
			{0, "Stop", "a", "", "answering"},
			{time.Second, "UserPromptSubmit", "a", "", "thinking"},
			{claudeLinger, "", "", "", "thinking"},
		},
		"interrupt": {
			{0, "MessageDisplay", "a", "", "answering"},
			{0, "Interrupt", "a", "", ""},
		},
		"waiting for permission": {
			{0, "PreToolUse", "a", "", "thinking"},
			{0, "Notification", "a", "", ""},
			{0, "PostToolBatch", "a", "", "thinking"},
		},
		"two sessions": {
			{0, "UserPromptSubmit", "a", "", "thinking"},
			{time.Second, "MessageDisplay", "b", "", "answering"},
			{0, "Interrupt", "b", "", "thinking"},
			{0, "Stop", "a", "", ""},
		},
		"one-off run": {
			{0, "MessageDisplay", "a", "", "answering"},
			{0, "Stop", "a", "", "answering"},
			{0, "SessionEnd", "a", "", "answering"},
			{claudeLinger, "", "", "", ""},
		},
		"last text overtaken by the end": {
			{0, "MessageDisplay", "a", "", "answering"},
			{time.Second, "Stop", "a", "", "answering"},
			{time.Millisecond, "MessageDisplay", "a", "", "answering"},
			{time.Millisecond, "SessionEnd", "a", "", "answering"},
			{claudeLinger, "", "", "", ""},
		},
		"only text overtaken by the end": {
			{0, "UserPromptSubmit", "a", "", "thinking"},
			{time.Second, "Stop", "a", "", ""},
			{time.Millisecond, "MessageDisplay", "a", "", "answering"},
			{claudeLinger, "", "", "", ""},
		},
		"text overtaken by an interrupt": {
			{0, "MessageDisplay", "a", "", "answering"},
			{time.Second, "Interrupt", "a", "", ""},
			{time.Millisecond, "MessageDisplay", "a", "", ""},
			{time.Millisecond, "SessionEnd", "a", "", ""},
			{time.Millisecond, "UserPromptSubmit", "a", "", "thinking"},
		},
		"text overtaken by a tool": {
			{0, "MessageDisplay", "a", "", "answering"},
			{time.Second, "PreToolUse", "a", "", "thinking"},
			{time.Millisecond, "MessageDisplay", "a", "", "thinking"},
		},
		"turn continued by a stop hook": {
			{0, "PreToolUse", "a", "", "thinking"},
			{time.Second, "Stop", "a", "", ""},
			{claudeLate, "PreToolUse", "a", "", "thinking"},
		},
		"late subagent": {
			{0, "PreToolUse", "a", "", "thinking"},
			{0, "Stop", "a", "", ""},
			{0, "PreToolUse", "a", "sub", ""},
		},
		"killed session": {
			{0, "PreToolUse", "a", "", "thinking"},
			{claudeStale - 1, "", "", "", "thinking"},
			{1, "", "", "", ""},
		},
		"unknown event": {{0, "PreCompact", "a", "", ""}},
	}
	for name, steps := range tests {
		t.Run(name, func(t *testing.T) {
			tracker, now := make(claudeTracker), time.Now()
			for i, s := range steps {
				now = now.Add(s.after)
				if s.event != "" {
					tracker.add(claudeEvent{Name: s.event, Session: s.session, Agent: s.agent}, now)
				}
				if got, _ := tracker.target(now); got != s.want {
					t.Fatalf("step %d (%s): got %q, want %q", i, s.event, got, s.want)
				}
			}
		})
	}
}

// TestClaudeState checks the fallbacks for packs without the usual states.
func TestClaudeState(t *testing.T) {
	tests := []struct {
		states, want, name string
		ok                 bool
	}{
		{"idle,thinking,answering", "answering", "answering", true},
		{"idle,thinking", "answering", "thinking", true},
		{"wave,idle,thinking", "", "idle", true},
		{"wave,sleep", "", "wave", true},
		{"wave,sleep", "thinking", "", false},
	}
	for _, tt := range tests {
		p := &pack{}
		for _, s := range strings.Split(tt.states, ",") {
			p.States = append(p.States, packState{Name: s})
		}
		if name, ok := claudeState(p, tt.want); name != tt.name || ok != tt.ok {
			t.Errorf("%s in %s: got %q, %v", tt.want, tt.states, name, ok)
		}
	}
}

// TestClaudeHook sends events through the socket, as the plugin does, and
// covers a leftover socket file and a second copy.
func TestClaudeHook(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	runClaudeHook(strings.NewReader(`{"hook_event_name":"Stop","session_id":"a"}`)) // nobody listens
	path, err := claudeSocket()
	if err != nil {
		t.Fatal(err)
	}
	stale, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	stale.Close() // leaves the file behind, like a crash

	var l *claudeListener
	states := make(chan string, 8)
	ready := make(chan struct{})
	l, err = listenClaude(func() { <-ready; states <- l.state.Load().(string) })
	if err != nil {
		t.Fatal(err)
	}
	close(ready)
	if _, err := listenClaude(func() {}); err == nil {
		t.Error("a second copy took over the socket")
	}
	for _, s := range []struct{ input, want string }{
		{`{"hook_event_name":"UserPromptSubmit","session_id":"a","prompt":"` + strings.Repeat("x", 1<<20) + `"}`, "thinking"},
		{`{"hook_event_name":"MessageDisplay","session_id":"a","delta":"hi"}`, "answering"},
		{`not json`, ""},
		{`{"hook_event_name":"Interrupt","session_id":"a"}`, ""},
	} {
		runClaudeHook(strings.NewReader(s.input))
		if s.input == "not json" {
			continue
		}
		select {
		case got := <-states:
			if got != s.want {
				t.Fatalf("got %q, want %q", got, s.want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no change to %q", s.want)
		}
	}
	if got := l.text.Load(); got != "" {
		t.Errorf("the reply %q was passed on with the bubble off", got)
	}
	if err := (settings{Bubble: true}).save(); err != nil {
		t.Fatal(err)
	}
	// The worst case for the datagram: every byte is escaped in JSON.
	runClaudeHook(strings.NewReader(`{"hook_event_name":"MessageDisplay","session_id":"a","message_id":"m","delta":"` +
		strings.Repeat(`\u0001`, 2*speechKept) + `\nthe end"}`))
	select {
	case <-states:
	case <-time.After(5 * time.Second):
		t.Fatal("the reply did not arrive")
	}
	if got := l.text.Load(); got != "the end" {
		t.Errorf("got the text %q", got)
	}
	l.close()
	if _, err := os.Stat(path); err == nil {
		t.Error("the socket file was left behind")
	}
}
