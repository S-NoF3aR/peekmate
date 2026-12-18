package main

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestSpeechText covers the Markdown Claude usually writes.
func TestSpeechText(t *testing.T) {
	for in, want := range map[string]string{
		"## Done\n\nIt **works** with `go test`.\n": "Done\nIt works with go test.",
		"* an *italic word*, **bold**, 2 * 3 * 4":   "• an italic word, bold, 2 * 3 * 4",
		"- one\n* two\n":                         "• one\n• two",
		"See [the docs](https://example.com/a).": "See the docs.",
		"Run:\n```sh\nrm x\n```\nThen stop.":     "Run:\n[code]\nThen stop.",
		"| A | B |\n| --- | :-: |\n| 1 | 2 |":    "A  B\n1  2",
		"a\x00b\x1b[1m":                          "ab[1m",
		"1\n2\n3\n4\n5\n6\n7\n8":                 "… 2\n3\n4\n5\n6\n7\n8",
		"":                                       "",
		"```\nonly code that is still being written in full": "[code]",
	} {
		if got := speechText(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	long := speechText(strings.Repeat("größe ", 200))
	if n := utf8.RuneCountInString(long); n > speechRunes+2 || !strings.HasPrefix(long, "… größe") {
		t.Errorf("got %d characters: %q", n, long)
	}
}

// TestClaudeSpeech plays a streamed reply.
func TestClaudeSpeech(t *testing.T) {
	var c claudeSpeech
	now := time.Now()
	show := func(want string) {
		t.Helper()
		if got, _ := c.target(now); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	say := func(message, text, agent string) {
		c.add(claudeEvent{Name: "MessageDisplay", Message: message, Text: text, Agent: agent}, now)
	}
	show("")
	say("m1", "Hello.\n", "")
	say("m1", "More.\n", "")
	say("m1", "", "") // the final batch may be empty
	show("Hello.\nMore.")
	say("s", "from a subagent", "sub")
	show("Hello.\nMore.")
	say("m2", "Next.", "")
	show("Next.")
	_, wait := c.target(now)
	now = now.Add(wait)
	show("")
	say("m3", "Again.", "")
	c.add(claudeEvent{Name: "UserPromptSubmit"}, now)
	show("")
}

// TestPlaceBubble checks the bubble stays on the screen and points at the head.
func TestPlaceBubble(t *testing.T) {
	work := rectangle{0, 30, 1000, 700}
	size := rectangle{W: 200, H: 100}
	for name, tt := range map[string]struct {
		head  point
		feet  int32
		x, y  int32
		tail  float64
		below bool
	}{
		"above":         {point{500, 400}, 700, 400, 300, 100, false},
		"right edge":    {point{950, 400}, 700, 800, 300, 150, false},
		"in the corner": {point{995, 400}, 700, 800, 300, 174, false},
		"no room above": {point{500, 60}, 360, 400, 360, 100, true},
		"no room":       {point{500, 60}, 700, 400, 30, 100, false},
	} {
		place, tail, below := placeBubble(size, work, tt.head, tt.feet)
		if place.X != tt.x || place.Y != tt.y || tail != tt.tail || below != tt.below {
			t.Errorf("%s: got %v, tail %v, below %v", name, place, tail, below)
		}
	}
}
