package main

import (
	"regexp"
	"strings"
	"unicode/utf16"
)

// Formatted messages go to the watch as text with marks of one byte in between, see watch/src/c/rich.c. Every
// mark turns something on, and the next one of the same kind off again. The watch knows a few more marks, for
// quotes, code blocks and lists, which Signal has no use for.
const (
	markBold = 1 + iota
	markItalic
	markStrike
	markUnderline
	markCode
)

var marks = regexp.MustCompile("[\x01-\x08]")

// textStyle and mention say which part of a text they are about, counted in UTF-16 units.
type textStyle struct {
	Style         string
	Start, Length int
}

type mention struct {
	Number, UUID  string
	Start, Length int
}

var styleMarks = map[string]byte{"BOLD": markBold, "ITALIC": markItalic, "STRIKETHROUGH": markStrike, "MONOSPACE": markCode}

// span cuts a part down to what is inside the text, as others can send any numbers.
func span(start, length, size int) (int, int) {
	if start < 0 || length <= 0 || start >= size {
		return 0, 0
	}
	return start, start + min(length, size-start)
}

// styled returns what a message says, as plain text and with marks if it has any formatting.
func styled(text string, styles []textStyle, mentions []mention, name func(mention) string) (plain, rich string) {
	units := utf16.Encode([]rune(text))
	on := make([]byte, len(units)) // one bit for each mark
	const spoiler = 1
	for _, s := range styles {
		bit := byte(spoiler)
		if s.Style != "SPOILER" {
			if bit = 1 << styleMarks[s.Style]; bit == 1 {
				continue // a style of the future
			}
		}
		from, to := span(s.Start, s.Length, len(units))
		for i := from; i < to; i++ {
			on[i] |= bit
		}
	}
	people := map[int]mention{}
	for _, m := range mentions {
		if from, to := span(m.Start, m.Length, len(units)); to > from {
			m.Length = to - from
			people[from] = m
		}
	}
	var out strings.Builder
	var now byte
	write := func(want byte, s string) {
		for m := byte(markBold); m <= markCode; m++ {
			if (now^want)>>m&1 == 1 {
				out.WriteByte(m)
			}
		}
		now = want
		out.WriteString(s)
	}
	for i := 0; i < len(units); {
		if on[i]&spoiler != 0 { // not for everybody who looks at the watch
			write(0, "[Spoiler]")
			for i < len(units) && on[i]&spoiler != 0 {
				i++
			}
			continue
		}
		if m, ok := people[i]; ok {
			write(on[i]|1<<markBold, marks.ReplaceAllString("@"+name(m), ""))
			i += m.Length
			continue
		}
		size := 1
		if i+1 < len(units) && utf16.DecodeRune(rune(units[i]), rune(units[i+1])) != '\uFFFD' {
			size = 2
		}
		if s := marks.ReplaceAllString(string(utf16.Decode(units[i:i+size])), ""); s != "" {
			write(on[i], s)
		}
		i += size
	}
	rich = strings.TrimSpace(out.String())
	if plain = strings.TrimSpace(withoutMarks(rich)); !marks.MatchString(rich) {
		rich = ""
	}
	return
}

// withoutMarks is for places that show plain text: notifications and the list of chats
func withoutMarks(s string) string { return marks.ReplaceAllString(s, "") }

// richForWatch is forWatch for text with marks
func richForWatch(s string, latin bool) string {
	var out strings.Builder
	from := 0
	for _, at := range marks.FindAllStringIndex(s, -1) {
		out.WriteString(forWatch(s[from:at[0]], latin))
		out.WriteString(s[at[0]:at[1]])
		from = at[1]
	}
	out.WriteString(forWatch(s[from:], latin))
	return out.String()
}
