package main

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// --- finding somebody by their spoken name ---

// Found is a chat, or a person to start one with.
type Found struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
	DM     bool   `json:"dm"`
	score  float64
	at     int64
}

// sound reduces a word to roughly how it is pronounced, since dictation does not know how names are written.
func sound(s string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(strings.ToLower(strings.ReplaceAll(s, "ß", "ss"))) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if t, ok := cyrillic[r]; ok {
			b.WriteString(t)
		} else if t, ok := greek[r]; ok {
			b.WriteString(t)
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	w := soundRules.Replace(b.String())
	var out []rune
	for _, r := range w {
		if len(out) == 0 || out[len(out)-1] != r {
			out = append(out, r)
		}
	}
	return string(out)
}

var soundRules = strings.NewReplacer("sch", "s", "sh", "s", "ch", "k", "ck", "k", "ph", "f", "th", "t", "qu", "kw", "c", "k", "q", "k",
	"y", "i", "ie", "i", "ai", "ei", "ae", "a", "oe", "o", "ue", "u", "v", "f", "w", "f", "z", "s", "x", "ks", "dt", "t", "j", "i")

func wordsOf(s string) (out []string) {
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.M, r) }) {
		if k := sound(w); k != "" {
			out = append(out, k)
		}
	}
	return
}

// similar compares two words, from 0 to 1.
func similar(x, y string) float64 {
	a, b := []rune(x), []rune(y)
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range a {
		diag := row[0]
		row[0] = i + 1
		for j := range b {
			cost := diag
			if a[i] != b[j] {
				cost++
			}
			diag = row[j+1]
			row[j+1] = min(cost, row[j]+1, row[j+1]+1)
		}
	}
	s := 1 - float64(row[len(b)])/float64(max(len(a), len(b)))
	if len(a) >= 3 && strings.HasPrefix(y, x) {
		s = max(s, 0.85) // "Alex" for Alexander
	}
	return s
}

// nameScore says how well a name fits what was said: how much of what was said is in it, and a little how
// much of the name was said.
func nameScore(said []string, name string) float64 {
	parts := wordsOf(name)
	if len(said) == 0 || len(parts) == 0 {
		return 0
	}
	cover := func(from, in []string, flip bool) (sum float64) {
		for _, f := range from {
			best := 0.0
			for _, w := range in {
				if flip {
					best = max(best, similar(w, f))
				} else {
					best = max(best, similar(f, w))
				}
			}
			if best >= 0.5 {
				sum += best
			}
		}
		return sum / float64(len(from))
	}
	s := 0.8*cover(said, parts, false) + 0.2*cover(parts, said, true)
	return max(s, similar(strings.Join(said, ""), strings.Join(parts, "")))
}

// Words people say around the name
var filler = map[string]bool{"message": true, "text": true, "write": true, "send": true, "to": true, "a": true, "the": true, "nachricht": true,
	"an": true, "schreib": true, "schreibe": true, "sende": true, "eine": true, "chat": true, "mit": true, "with": true}

func spoken(q string) []string {
	var kept []string
	for _, w := range strings.Fields(q) {
		if !filler[strings.ToLower(strings.Trim(w, ".,!?"))] {
			kept = append(kept, w)
		}
	}
	if words := wordsOf(strings.Join(kept, " ")); len(words) > 0 {
		return words
	}
	return wordsOf(q)
}

const maxFound = 8

// find looks for chats and people whose name sounds like what was said, the best first.
func (a *Account) find(query string) ([]Found, error) {
	said := spoken(query)
	if len(said) == 0 {
		return []Found{}, nil
	}
	lang := a.b.store.settings(a.User).Lang
	infos, err := a.chats.infos(`WHERE c.hidden = 0`)
	if err != nil {
		return nil, err
	}
	people, err := a.chats.people()
	if err != nil {
		return nil, err
	}
	type hit struct {
		Found
		key ChatID
	}
	var hits []hit
	add := func(chat ChatID, name, detail string) error {
		score := nameScore(said, name)
		if score < 0.6 {
			return nil
		}
		last, err := a.chats.last(chat, 1)
		if err != nil {
			return err
		}
		h := hit{Found{Name: name, Detail: detail, DM: isDM(chat), score: score}, chat}
		if len(last) > 0 {
			h.at = last[0].Came
		}
		hits = append(hits, h)
		return nil
	}
	hidden := map[ChatID]bool{}
	if all, err := a.chats.infos(`WHERE c.hidden = 1`); err == nil {
		for _, i := range all {
			hidden[i.ID] = true
		}
	}
	for _, i := range infos {
		if isDM(i.ID) {
			continue // below, with the others
		}
		if err = add(i.ID, a.name(i), word(lang, "group")); err != nil {
			return nil, err
		}
	}
	for _, p := range people {
		chat, name, detail := personChat(p.ID), p.Name, p.Number
		if hidden[chat] {
			continue
		}
		if p.ID == string(a.User) {
			name = word(lang, "self")
		}
		if detail == "" {
			detail = word(lang, "person")
		}
		if err = add(chat, name, detail); err != nil {
			return nil, err
		}
	}
	slices.SortStableFunc(hits, func(x, y hit) int {
		if d := x.score - y.score; d > 0.05 || d < -0.05 {
			return int(min(max((y.score-x.score)*100, -1), 1))
		} else if x.DM != y.DM {
			if x.DM {
				return -1
			}
			return 1
		}
		return int(min(max(y.at-x.at, -1), 1))
	})
	out := []Found{}
	for _, h := range hits {
		if len(out) == maxFound || h.score < hits[0].score-0.3 {
			break
		}
		if h.ID, err = a.b.store.chatHandle(a.User, h.key); err != nil {
			return nil, err
		}
		out = append(out, h.Found)
	}
	return out, nil
}
