package main

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	speechRunes = 240 // the most text in the bubble
	speechLines = 7
	// speechKept is how many bytes of a message are kept while it streams in,
	// and how many the hook sends at once. It has to fit into one datagram.
	speechKept = 4096
)

// claudeSpeech collects what Claude writes, for the speech bubble.
type claudeSpeech struct {
	message string // ID of the message being written
	raw     string
	until   time.Time // when the text has been up long enough to read
}

// add records an event that arrived at now.
func (c *claudeSpeech) add(ev claudeEvent, now time.Time) {
	if ev.Agent != "" {
		return
	}
	switch {
	case ev.Name == "UserPromptSubmit":
		*c = claudeSpeech{}
	case ev.Name == "MessageDisplay" && ev.Text != "":
		if ev.Message != c.message {
			c.message, c.raw = ev.Message, ""
		}
		c.raw = lastBytes(c.raw+ev.Text, speechKept)
		read := time.Duration(utf8.RuneCountInString(speechText(c.raw))) * 60 * time.Millisecond
		c.until = now.Add(5*time.Second + read)
	}
}

// target returns the text to show, or "", and how long that stays true
// without another event (0 if for good).
func (c *claudeSpeech) target(now time.Time) (string, time.Duration) {
	if left := c.until.Sub(now); left > 0 {
		return speechText(c.raw), left
	}
	return "", 0
}

// lastBytes returns at most the last n bytes of s, cut between characters.
func lastBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := len(s) - n
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

var (
	markdownLink   = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	markdownPrefix = regexp.MustCompile(`^\s*(#{1,6} |> ?)`)
	markdownBullet = regexp.MustCompile(`^\s*[-*] `)
	markdownItalic = regexp.MustCompile(`\*([^*\s](?:[^*]*[^*\s])?)\*`)
	markdownRule   = regexp.MustCompile(`^[\s|:*-]*-[\s|:*-]*$`)
	markdownMarks  = strings.NewReplacer("**", "", "`", "", " | ", "  ")
)

// speechText turns the end of a Markdown message into a few plain lines. Code
// blocks are left out, as nobody would say them.
func speechText(markdown string) string {
	var lines []string
	code := false
	for _, line := range strings.Split(markdown, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			if code = !code; code {
				lines = append(lines, "[code]")
			}
			continue
		}
		if code || markdownRule.MatchString(line) {
			continue
		}
		line = markdownPrefix.ReplaceAllString(line, "")
		line = markdownBullet.ReplaceAllString(line, "• ")
		line = markdownMarks.Replace(markdownLink.ReplaceAllString(line, "$1"))
		line = markdownItalic.ReplaceAllString(line, "$1")
		line = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1 // GTK takes C strings, which a NUL would cut short
			}
			return r
		}, strings.ToValidUTF8(line, ""))
		if line = strings.Trim(line, " |"); line != "" {
			lines = append(lines, line)
		}
	}
	cut := len(lines) > speechLines
	if cut {
		lines = lines[len(lines)-speechLines:]
	}
	text := strings.Join(lines, "\n")
	if runes := []rune(text); len(runes) > speechRunes {
		cut = true
		text = string(runes[len(runes)-speechRunes:])
		if _, rest, ok := strings.Cut(text, " "); ok {
			text = rest // do not start inside a word
		}
	}
	if cut {
		text = "… " + text
	}
	return text
}
