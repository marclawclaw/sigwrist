package main

import (
	"archive/zip"
	"bytes"
	"io"
	"net/url"
	"strings"
	"testing"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestDownloadCarriesAddress(t *testing.T) {
	var in bytes.Buffer
	zw := zip.NewWriter(&in)
	files := map[string]string{"pebble-js-app.js": "var s = '" + serverPlaceholder + "';", "emery/pebble-app.bin": "\x00binary " + serverPlaceholder}
	for name, content := range files {
		_, _ = must(zw.Create(name)).Write([]byte(content))
	}
	_ = zw.Close()
	out := must(withAddress(in.Bytes(), "https://pebble.example.org"))
	zr := must(zip.NewReader(bytes.NewReader(out), int64(len(out))))
	if len(zr.File) != len(files) {
		t.Fatal("files lost")
	}
	for _, f := range zr.File {
		got := string(must(io.ReadAll(must(f.Open()))))
		want := files[f.Name]
		if f.Name == "pebble-js-app.js" {
			want = "var s = 'https://pebble.example.org';"
		}
		if got != want {
			t.Errorf("%s: %q", f.Name, got)
		}
	}
}

func TestPushOnlyToPushServices(t *testing.T) {
	p := &Push{b: &Bridge{cfg: &Config{}}}
	for endpoint, want := range map[string]bool{
		"https://web.push.apple.com/abc": true, "https://fcm.googleapis.com/fcm/send/x": true, "https://eu.notify.windows.com/x": true,
		"http://web.push.apple.com/abc": false, "https://web.push.apple.com:8443/abc": false, "https://evilpush.apple.com.evil.org/": false,
		"https://user@web.push.apple.com/": false, "https://127.0.0.1/": false, "https://notify.windows.com.evil.org/": false,
	} {
		if p.allowed(endpoint) != want {
			t.Errorf("%s should be %v", endpoint, want)
		}
	}
}

func TestShorten(t *testing.T) {
	if got := shorten("Grüße 😊 an alle", 8); got != "Grüße 😊…" && got != "Grüße…" {
		t.Errorf("%q", got)
	}
	if got := shorten("kurz", 10); got != "kurz" {
		t.Errorf("%q", got)
	}
}

func TestPairing(t *testing.T) {
	p := newPairings()
	code, secret := p.start("Pebble")
	if _, known := p.poll("nonsense"); known {
		t.Error("unknown secret accepted")
	}
	create := func(string) (string, error) { return "token", nil }
	if err := p.link(code, create); err != nil {
		t.Fatal(err)
	}
	if p.link(code, create) == nil {
		t.Error("a code works twice")
	}
	if token, known := p.poll(secret); token != "token" || !known {
		t.Error("no token")
	}
	if _, known := p.poll(secret); known {
		t.Error("the token is handed out twice")
	}
	claim := p.newClaim("anna", 0)
	if c, ok := p.claim(claim, false); !ok || c.user != "anna" {
		t.Error("claim failed")
	}
	if _, ok := p.claim(claim, false); ok {
		t.Error("a claim works twice")
	}
	if _, ok := p.claim(p.newClaim("anna", 0), true); ok {
		t.Error("the code for a phone opens a web session")
	}
	if _, ok := p.claim(p.newClaim("anna", 7), false); ok {
		t.Error("the code for a web session connects a phone")
	}
}

func TestSecretsNeedTheirKey(t *testing.T) {
	dir := t.TempDir()
	create := func() ([]byte, error) { return []byte("vapid"), nil }
	if got := must(must(openStore(dir, make([]byte, 32))).secret("x", create)); string(got) != "vapid" {
		t.Fatal(string(got))
	}
	if _, err := must(openStore(dir, bytes.Repeat([]byte{1}, 32))).secret("x", create); err == nil {
		t.Error("readable with another master key")
	}
}

func TestForWatch(t *testing.T) {
	for in, want := range map[string]string{
		"Grüße, schön! 😊": "Grüße, schön! 😊",
		"schön":          "schön", // how Apple devices sometimes write it
		"a b‑c":           "a b-c",
		"𝓗𝓮𝓵𝓵𝓸 𝗪𝗼𝗿𝗹𝗱 ＡＢ": "Hello World AB",
		"Tiếng Việt":  "Tieng Viet",
		"20 ℃ → 10²":  "20 °C → 10²",
		"👍🏽 ok ✓":     "👍 ok ✔",
		"👨‍👩‍👧 ❤️":    "👨👩👧 ❤",
		"🗿 🕏 ×":       "🗿 [bowl of hygieia] x",
		"日本語です ok":    "[…] ok",
		"Привет, Юля": "Privet, Yulya",
		"Καλημέρα":    "Kalimera",
	} {
		got := forWatch(in, true)
		if got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
		for _, r := range got {
			if !onWatch[r] {
				t.Errorf("%q still has %U", got, r)
			}
		}
	}
	// A watch with a language pack keeps its letters
	if got := forWatch("Привет  日本", false); got != "Привет  日本" {
		t.Errorf("with language pack: %q", got)
	}
	// Nothing at all may end up as an empty box
	for r := rune(32); r < 0x1FFFF; r++ {
		for _, c := range forWatch(string(r), true) {
			if !onWatch[c] {
				t.Fatalf("%U became %U", r, c)
			}
		}
	}
}

func TestNameScore(t *testing.T) {
	names := []string{"Clara Schäfer", "Klaus Meier", "Anna-Lena", "Ben 🚲", "Familie 🏡", "Yannick Weiß", "Oma Gerda", "Юля", "Alexander Vogt"}
	for said, want := range map[string]string{
		"Klara Schaefer": "Clara Schäfer", "Clara": "Clara Schäfer", "Claus Mayer": "Klaus Meier", "Annalena": "Anna-Lena",
		"Nachricht an Ben": "Ben 🚲", "Familie": "Familie 🏡", "Janik Weiss": "Yannick Weiß", "Oma": "Oma Gerda", "Yulya": "Юля",
		"Alex Vogt": "Alexander Vogt", "send a message to Gerda.": "Oma Gerda",
	} {
		best, score := "", 0.0
		for _, n := range names {
			if s := nameScore(spoken(said), n); s > score {
				best, score = n, s
			}
		}
		if best != want || score < 0.6 {
			t.Errorf("%q found %q (%.2f), want %q", said, best, score, want)
		}
	}
	for _, n := range names {
		if s := nameScore(spoken("Wolfgang"), n); s >= 0.6 {
			t.Errorf("Wolfgang found %q (%.2f)", n, s)
		}
	}
}

func TestDeclarativePush(t *testing.T) {
	p := &Push{b: &Bridge{cfg: &Config{BaseURL: must(url.Parse("https://pebble.example.org"))}}}
	want := `{"notification":{"title":"Ben","body":"Hi","tag":"chat-1","navigate":"https://pebble.example.org/"},"web_push":8030}`
	if got := string(p.payload(pushNote{Title: "Ben", Body: "Hi", Tag: "chat-1"})); got != want {
		t.Fatal(got)
	}
	if got := string(p.payload(pushNote{Body: "Hi"})); !strings.Contains(got, `"title":"Signal"`) {
		t.Fatal("Safari drops a notification without a title:", got)
	}
}

func TestAllowed(t *testing.T) {
	const anna = UserID("11111111-1111-4111-8111-111111111111")
	for _, c := range []struct {
		accounts []string
		number   string
		user     UserID
		want     bool
	}{
		{[]string{"+49 151 123"}, "+49151123", anna, true},
		{[]string{"+49151123"}, "+491511234", anna, false},
		{[]string{"+49151123"}, "", anna, false},
		{[]string{string(anna)}, "", anna, true},
		{[]string{strings.ToUpper(string(anna))}, "+1", anna, true},
		{[]string{string(anna)}, "+1", "other", false},
		{nil, "+1", anna, false},
	} {
		if got := (&Config{Accounts: c.accounts}).allowed(c.number, c.user); got != c.want {
			t.Errorf("%v: %v", c, got)
		}
	}
}

func TestFormatting(t *testing.T) {
	show := strings.NewReplacer("\x01", "{b}", "\x02", "{i}", "\x03", "{s}", "\x05", "{c}")
	name := func(m mention) string { return m.UUID }
	for _, c := range []struct {
		text        string
		styles      []textStyle
		mentions    []mention
		plain, rich string
	}{
		{" plain ", nil, nil, "plain", ""},
		{"so good now", []textStyle{{"BOLD", 3, 4}}, nil, "so good now", "so {b}good{b} now"},
		{"😊 good", []textStyle{{"ITALIC", 3, 4}}, nil, "😊 good", "😊 {i}good"}, // an emoji counts twice
		{"abcd", []textStyle{{"BOLD", 0, 3}, {"STRIKETHROUGH", 1, 3}}, nil, "abcd", "{b}a{s}bc{b}d"},
		{"run ls", []textStyle{{"MONOSPACE", 4, 2}}, nil, "run ls", "run {c}ls"},
		{"it was him!", []textStyle{{"SPOILER", 7, 3}}, nil, "it was [Spoiler]!", ""},
		{"hi \uFFFC!", nil, []mention{{UUID: "Ben", Start: 3, Length: 1}}, "hi @Ben!", "hi {b}@Ben{b}!"},
		{"\uFFFC ate it", []textStyle{{"SPOILER", 0, 1}}, []mention{{UUID: "Ben", Start: 0, Length: 1}}, "[Spoiler] ate it", ""},
		{"a\x01b", nil, nil, "ab", ""},
		{"short", []textStyle{{"BOLD", -1, 2}, {"BOLD", 9, 9}, {"BOLD", 4, 1 << 62}, {"NEW", 0, 5}}, []mention{{UUID: "x", Start: 70, Length: 1}}, "short", "shor{b}t"},
	} {
		plain, rich := styled(c.text, c.styles, c.mentions, name)
		if rich = show.Replace(rich); plain != c.plain || rich != c.rich {
			t.Errorf("%q:\n%q\n%q", c.text, plain, rich)
		}
	}
	if got := richForWatch("\x01𝓖𝓸\x01 Да", true); got != "\x01Go\x01 Da" {
		t.Errorf("%q", got)
	}
}

func TestDescribe(t *testing.T) {
	for want, e := range map[string]*Entry{
		"Hallo":           {Kind: kindText, Text: "Hallo"},
		"Foto":            {Kind: kindPhoto},
		"Foto (3): Schau": {Kind: kindPhoto, Label: "3", Text: "Schau"},
		"Datei a.pdf":     {Kind: kindFile, Label: "a.pdf"},
		"Umfrage: Wohin?": {Kind: kindPoll, Text: "Wohin?"},
		"Sprachnachricht": {Kind: kindVoice},
	} {
		if got := describe(e, "de"); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	for _, kind := range []string{kindPhoto, kindVideo, kindVoice, kindAudio, kindFile, kindSticker, kindContact, kindPoll, kindOnce} {
		if word("en", kind) == "" || word("de", kind) == "" {
			t.Error("no word for", kind)
		}
	}
}
