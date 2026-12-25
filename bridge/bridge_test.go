package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/rs/zerolog"
)

const (
	anna    = "11111111-1111-4111-8111-111111111111"
	ben     = "22222222-2222-4222-8222-222222222222"
	clara   = "33333333-3333-4333-8333-333333333333"
	annaNum = "+491510000001"
	family  = "R3JvdXA="

	password = "a long setup password"
)

type sentCall struct {
	method string
	params map[string]any
}

// fakeSignal stands in for signal-cli.
type fakeSignal struct {
	mu       sync.Mutex
	calls    []sentCall
	accounts []map[string]any
	scan     chan map[string]any // what a phone that scans the code links
	fail     map[string]error
	hold     chan struct{} // while set, sending waits for it
	receive  func(string, json.RawMessage)
}

func (f *fakeSignal) up() bool { return true }

func (f *fakeSignal) call(ctx context.Context, method string, params map[string]any, out any) error {
	f.mu.Lock()
	f.calls = append(f.calls, sentCall{method, params})
	err, accounts, hold := f.fail[method], slices.Clone(f.accounts), f.hold
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if hold != nil && method == "send" {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var res any = map[string]any{}
	switch method {
	case "listAccounts":
		res = accounts
	case "startLink":
		res = map[string]string{"deviceLinkUri": "sgnl://linkdevice?uuid=x&pub_key=y"}
	case "finishLink":
		select {
		case who := <-f.scan:
			res = who
		case <-ctx.Done():
			return ctx.Err()
		}
	case "listContacts":
		res = []map[string]any{{"number": annaNum, "uuid": anna}, {"number": "+492", "uuid": ben, "name": "Ben Fischer"},
			{"uuid": clara, "number": nil, "profile": map[string]any{"givenName": "Clara", "familyName": "Schäfer"}}}
	case "listGroups":
		res = []map[string]any{{"id": family, "name": "Family", "isMember": true}}
	case "send", "sendReaction":
		res = map[string]any{"timestamp": params["timestamp"], "results": []map[string]any{{"type": "SUCCESS"}}}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(must(json.Marshal(res)), out)
}

func (f *fakeSignal) did(method string) (out []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.method == method {
			out = append(out, c.params)
		}
	}
	return
}

type world struct {
	*Bridge
	t      *testing.T
	signal *fakeSignal
	url    string
}

func until(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !f(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("waited in vain for ", what)
		}
	}
}

func newWorld(t *testing.T, dir string) *world {
	t.Helper()
	w := &world{t: t, signal: &fakeSignal{scan: make(chan map[string]any, 1), fail: map[string]error{},
		accounts: []map[string]any{{"number": annaNum, "aci": anna}}}}
	ctx, cancel := context.WithCancel(context.Background())
	cfg := &Config{BaseURL: must(url.Parse("http://bridge.test")), DataDir: dir, Downloads: dir, MasterKey: make([]byte, 32),
		Accounts: []string{annaNum}, Password: password, Keep: 24 * time.Hour}
	w.Bridge = must(startBridge(ctx, cfg, zerolog.New(zerolog.NewTestWriter(t)).Level(zerolog.WarnLevel), func(receive func(string, json.RawMessage)) Signal {
		w.signal.receive = receive
		return w.signal
	}))
	srv := httptest.NewServer(w.routes())
	w.url = srv.URL
	t.Cleanup(func() { srv.Close(); cancel(); w.stop() })
	return w
}

// linked is a world where Anna has linked her account and a watch.
func linked(t *testing.T) (*world, client) {
	w := newWorld(t, t.TempDir())
	if err := w.join(anna, annaNum, "en"); err != nil {
		t.Fatal(err)
	}
	until(t, "names", func() bool {
		return w.anna().chats.personName(ben) == "Ben Fischer" && w.anna().chats.exists(groupChat(family))
	})
	return w, client{t: t, base: w.url, token: must(w.store.addDevice(anna, "watch", "Pebble"))}
}

func (w *world) anna() *Account { return w.account(anna) }

func (w *world) event(format string, args ...any) {
	w.signal.receive(annaNum, json.RawMessage(fmt.Sprintf(format, args...)))
}

func (w *world) says(who string, at int64, message string) {
	w.event(`{"sourceNumber":null,"sourceUuid":%q,"sourceName":"x","timestamp":%d,"dataMessage":{"timestamp":%d,%s}}`, who, at, at, message)
}

func inGroup() string {
	return `"groupInfo":{"groupId":"` + family + `","groupName":"Family","type":"DELIVER"}`
}

type client struct {
	t     *testing.T
	base  string
	token string
	http  http.Client
}

func (c client) do(method, path string, in, out any) (int, string) {
	c.t.Helper()
	var body io.Reader
	if in != nil {
		body = bytes.NewReader(must(json.Marshal(in)))
	}
	req := must(http.NewRequest(method, c.base+path, body))
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res := must(c.http.Do(req))
	defer res.Body.Close()
	raw := must(io.ReadAll(res.Body))
	if out != nil && res.StatusCode == 200 {
		if err := json.Unmarshal(raw, out); err != nil {
			c.t.Fatal(err, string(raw))
		}
	}
	var e struct{ Error string }
	_ = json.Unmarshal(raw, &e)
	return res.StatusCode, e.Error
}

func (c client) ok(method, path string, in, out any) {
	c.t.Helper()
	if code, msg := c.do(method, path, in, out); code != 200 {
		c.t.Fatalf("%s %s: %d %s", method, path, code, msg)
	}
}

func (c client) chats() []Chat {
	c.t.Helper()
	var out struct{ Chats []Chat }
	c.ok("GET", "/api/chats", nil, &out)
	return out.Chats
}

func (c client) view(chat int64) *ChatView {
	c.t.Helper()
	v := &ChatView{}
	c.ok("GET", fmt.Sprint("/api/chats/", chat), nil, v)
	return v
}

func browser(t *testing.T, w *world) client {
	return client{t: t, base: w.url, http: http.Client{Jar: must(cookiejar.New(nil))}}
}

func TestLinkAndSignIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, t.TempDir())
	page := browser(t, w)
	if code, _ := page.do("GET", "/web/me", nil, nil); code != 401 {
		t.Fatal("open without signing in:", code)
	}
	var link struct{ QR, Secret string }
	page.ok("POST", "/web/login/link", map[string]string{"lang": "de", "password": password}, &link)
	if _, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(strings.TrimPrefix(link.QR, "data:image/png;base64,")))); err != nil {
		t.Fatal(err)
	}
	var state struct{ Done bool }
	page.ok("POST", "/web/login/linked", map[string]string{"secret": link.Secret}, &state)
	if state.Done {
		t.Fatal("linked before anybody scanned the code")
	}
	w.signal.scan <- map[string]any{"number": annaNum, "aci": anna}
	until(t, "the link", func() bool {
		page.ok("POST", "/web/login/linked", map[string]string{"secret": link.Secret}, &state)
		return state.Done
	})
	var me struct {
		User      string
		Connected bool
		Settings  Settings
	}
	page.ok("GET", "/web/me", nil, &me)
	if me.User != annaNum || !me.Connected || me.Settings.Lang != "de" {
		t.Fatal(me)
	}
	if code, _ := browser(t, w).do("POST", "/web/login/linked", map[string]string{"secret": link.Secret}, nil); code == 200 {
		t.Fatal("the secret works twice")
	}

	// Another browser needs the code from Note to Self
	other := browser(t, w)
	var asked struct{ Secret string }
	other.ok("POST", "/web/login/code", map[string]string{"number": "+49 999", "password": password}, &asked) // does not tell that it is unknown
	other.ok("POST", "/web/login/code", map[string]string{"number": "+49 151 0000001", "password": password}, &asked)
	until(t, "the code", func() bool { return len(w.signal.did("send")) == 1 })
	sent := w.signal.did("send")[0]
	if sent["noteToSelf"] != true || sent["recipient"] != nil {
		t.Fatal("the code went to somebody else:", sent)
	}
	code := regexp.MustCompile(`\d{4} \d{4}`).FindString(sent["message"].(string))
	if _, msg := other.do("POST", "/web/login/code", map[string]string{"secret": asked.Secret, "code": "x"}, nil); msg != "wrong_code" {
		t.Fatal(msg)
	}
	other.ok("POST", "/web/login/code", map[string]string{"secret": asked.Secret, "code": code}, nil)
	other.ok("GET", "/web/me", nil, nil)
	if _, msg := browser(t, w).do("POST", "/web/login/code", map[string]string{"secret": asked.Secret, "code": code}, nil); msg != "wrong_code" {
		t.Fatal("a code works twice")
	}
}

func TestCodeCannotBeGuessed(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	w.links.codes["s"] = &signInCode{user: anna, code: "12345678", at: time.Now()}
	for range codeTries {
		if _, err := w.checkCode("s", "00000000"); err == nil {
			t.Fatal("wrong code accepted")
		}
	}
	if _, err := w.checkCode("s", "12345678"); err == nil {
		t.Fatal("still valid after too many tries")
	}
	w.links.codes["s"] = &signInCode{user: anna, code: "12345678", at: time.Now().Add(-codeLife - time.Second)}
	if _, err := w.checkCode("s", "12345678"); err == nil {
		t.Fatal("still valid after its time")
	}
}

func TestStrangerCannotLink(t *testing.T) {
	t.Parallel()
	w := newWorld(t, t.TempDir())
	page := browser(t, w)
	var link struct{ Secret string }
	page.ok("POST", "/web/login/link", map[string]string{"password": password}, &link)
	w.signal.scan <- map[string]any{"number": "+666", "aci": ben}
	until(t, "the refusal", func() bool {
		_, msg := page.do("POST", "/web/login/linked", map[string]string{"secret": link.Secret}, nil)
		return msg == "user_not_allowed"
	})
	gone := w.signal.did("deleteLocalAccountData")
	if len(gone) != 1 || gone[0]["account"] != "+666" || w.account(ben) != nil {
		t.Fatal("the stranger's keys stay", gone)
	}
	if code, _ := page.do("GET", "/web/me", nil, nil); code != 401 {
		t.Fatal("signed in")
	}
}

func TestChat(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	at := now() - 10_000
	w.says(ben, at, `"message":"Hello there","textStyles":[{"style":"BOLD","start":0,"length":5}]`)
	w.says(ben, at, `"message":"Hello there"`) // once more
	w.says(clara, at+1, `"message":"Dinner?",`+inGroup())
	chats := watch.chats()
	if len(chats) != 2 || chats[0].Name != "Family" || chats[0].Preview != "Clara Schäfer: Dinner?" || chats[0].DM ||
		chats[1].Name != "Ben Fischer" || chats[1].Unread != 1 || !chats[1].DM {
		t.Fatalf("%+v", chats)
	}
	id := chats[1].ID
	v := watch.view(id)
	if len(v.Messages) != 1 || v.Messages[0].Rich != "\x01Hello\x01 there" || !v.Messages[0].Unread {
		t.Fatalf("%+v", v.Messages)
	}

	// Reading tells Signal which messages
	watch.ok("POST", fmt.Sprintf("/api/chats/%d/read", id), map[string]any{"msg": v.Messages[0].ID}, nil)
	receipt := w.signal.did("sendReceipt")
	if len(receipt) != 1 || receipt[0]["recipient"] != ben || !slices.Equal(receipt[0]["targetTimestamp"].([]int64), []int64{at}) {
		t.Fatal(receipt)
	}
	if watch.view(id).Unread {
		t.Fatal("still unread")
	}

	// A reply that is sent twice arrives once
	path := fmt.Sprintf("/api/chats/%d/send", id)
	reply := map[string]any{"op": "watch-0001", "text": " Hi Ben ", "msg": v.Messages[0].ID, "reply": true}
	watch.ok("POST", path, reply, nil)
	watch.ok("POST", path, reply, nil)
	sent := w.signal.did("send")
	if len(sent) != 1 || sent[0]["message"] != "Hi Ben" || sent[0]["quoteTimestamp"] != at || sent[0]["quoteAuthor"] != ben || sent[0]["account"] != annaNum {
		t.Fatal(sent)
	}
	v = watch.view(id)
	if len(v.Messages) != 2 || !v.Messages[1].Own || !v.Messages[1].Reply {
		t.Fatalf("%+v", v.Messages)
	}
	first := &Message{}
	watch.ok("GET", fmt.Sprintf("/api/chats/%d/original/%d", id, v.Messages[1].ID), nil, first)
	if first.Text != "Hello there" {
		t.Fatal(first)
	}

	// Reactions of both, an edit, and deleting
	watch.ok("POST", path, map[string]any{"op": "watch-0002", "react": "👍", "msg": v.Messages[0].ID}, nil)
	if r := w.signal.did("sendReaction"); len(r) != 1 || r[0]["targetAuthor"] != ben || r[0]["targetTimestamp"] != at || r[0]["emoji"] != "👍" {
		t.Fatal(r)
	}
	w.event(`{"sourceUuid":%q,"editMessage":{"targetSentTimestamp":%d,"dataMessage":{"timestamp":%d,"message":"Hello you"}}}`, ben, at, at+500)
	if m := watch.view(id).Messages[0]; m.Text != "Hello you" || m.Reactions != "👍" {
		t.Fatalf("%+v", m)
	}
	w.event(`{"sourceUuid":%q,"dataMessage":{"timestamp":%d,"remoteDelete":{"targetTimestamp":%d}}}`, clara, at+600, at)
	if n := len(watch.view(id).Messages); n != 2 {
		t.Fatal("somebody else deleted it")
	}
	w.event(`{"sourceUuid":%q,"dataMessage":{"timestamp":%d,"remoteDelete":{"targetTimestamp":%d}}}`, ben, at+600, at+500) // names the edited version
	if n := len(watch.view(id).Messages); n != 1 {
		t.Fatal("not deleted")
	}

	// Another chat's message cannot be reached through this one
	other := watch.view(chats[0].ID).Messages[0].ID
	if code, _ := watch.do("POST", path, map[string]any{"op": "watch-0003", "react": "👍", "msg": other}, nil); code != 404 {
		t.Fatal(code)
	}
}

func TestFailedSendCanBeRepeated(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	w.says(ben, now(), `"message":"Hi"`)
	path := fmt.Sprintf("/api/chats/%d/send", watch.chats()[0].ID)
	w.signal.mu.Lock()
	w.signal.fail["send"] = context.DeadlineExceeded
	w.signal.mu.Unlock()
	in := map[string]any{"op": "watch-0001", "text": "Yes"}
	if code, _ := watch.do("POST", path, in, nil); code != 504 {
		t.Fatal(code)
	}
	w.signal.mu.Lock()
	delete(w.signal.fail, "send")
	w.signal.mu.Unlock()
	watch.ok("POST", path, in, nil)
	if sent := w.signal.did("send"); len(sent) != 2 || sent[0]["timestamp"] != sent[1]["timestamp"] {
		t.Fatal("the second try is another message", sent)
	}
}

func TestOtherDevices(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	at := now() - 1000
	w.says(ben, at, `"message":"One"`)
	w.says(ben, at+1, `"message":"Two"`)
	w.event(`{"sourceUuid":%q,"syncMessage":{"readMessages":[{"senderUuid":%q,"timestamp":%d}]}}`, anna, ben, at)
	if n := watch.chats()[0].Unread; n != 1 {
		t.Fatal(n)
	}
	w.event(`{"sourceUuid":%q,"syncMessage":{"sentMessage":{"destinationUuid":%q,"timestamp":%d,"message":"From my phone"}}}`, anna, ben, at+2)
	c := watch.chats()[0]
	if c.Unread != 0 || c.Preview != "You: From my phone" {
		t.Fatalf("%+v", c)
	}
	w.event(`{"sourceUuid":%q,"syncMessage":{"sentMessage":{"destinationUuid":%q,"timestamp":%d,"message":"Milk"}}}`, anna, anna, at+3)
	if c := watch.chats()[0]; c.Name != "Note to Self" {
		t.Fatalf("%+v", c)
	}
}

func TestDisappearingAndViewOnce(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	folder := filepath.Join(w.cfg.signalDir(), "attachments")
	_ = os.MkdirAll(folder, 0o700)
	var pic bytes.Buffer
	_ = png.Encode(&pic, image.NewGray(image.Rect(0, 0, 40, 20)))
	for _, name := range []string{"once.png", "gone.png", "voice.aac"} {
		_ = os.WriteFile(filepath.Join(folder, name), pic.Bytes(), 0o600)
	}
	there := func(name string) bool { _, err := os.Stat(filepath.Join(folder, name)); return err == nil }
	at := now() - 5000
	w.says(ben, at, `"viewOnce":true,"attachments":[{"contentType":"image/png","id":"once.png"}]`)
	w.says(ben, at+1, `"attachments":[{"contentType":"audio/aac","id":"voice.aac","isVoiceNote":true}]`)
	w.says(ben, at+2, `"expiresInSeconds":1,"attachments":[{"contentType":"image/png","id":"gone.png","width":40,"height":20}]`)
	if there("once.png") || there("voice.aac") || !there("gone.png") {
		t.Fatal("wrong files kept")
	}
	id := watch.chats()[0].ID
	v := watch.view(id)
	if v.Messages[0].Picture != nil || !strings.HasPrefix(v.Messages[0].Text, "View-once") || v.Messages[2].Picture == nil {
		t.Fatalf("%+v", v.Messages)
	}
	shot := &WatchPicture{}
	watch.ok("GET", fmt.Sprintf("/api/chats/%d/picture/%d?w=100&h=10", id, v.Messages[2].ID), nil, shot)
	if shot.W != 20 || shot.H != 10 {
		t.Fatal(shot)
	}
	w.anna().forgetDue()
	if len(watch.view(id).Messages) != 3 {
		t.Fatal("disappeared before it was read")
	}
	watch.ok("POST", fmt.Sprintf("/api/chats/%d/read", id), map[string]any{"msg": 0}, nil)
	time.Sleep(1100 * time.Millisecond)
	w.anna().forgetDue()
	if len(watch.view(id).Messages) != 2 || there("gone.png") {
		t.Fatal("still there")
	}
	// Old messages go too
	w.says(ben, now()-25*3600_000, `"message":"yesterday"`)
	w.anna().forgetDue()
	if len(watch.view(id).Messages) != 2 {
		t.Fatal("old message stays")
	}
}

func TestFilesStayInside(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	secret := filepath.Join(w.cfg.DataDir, "secret.png")
	_ = os.WriteFile(secret, []byte("x"), 0o600)
	w.says(ben, now(), `"viewOnce":true,"attachments":[{"contentType":"image/png","id":"../../secret.png"}]`)
	w.says(ben, now()+1, `"sticker":{"packId":"../..","stickerId":1}`)
	w.deleteFile("attachments/../../secret.png")
	if _, err := os.Stat(secret); err != nil {
		t.Fatal("deleted a file elsewhere")
	}
	if _, err := w.loadPicture("../secret.png"); err == nil {
		t.Fatal("read a file elsewhere")
	}
	watch.chats()
}

func TestGroupsNotify(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	alerts := func() int { return len(must(w.store.alertsAfter(anna, 0, 100))) }
	expect := func(what string, n int) {
		t.Helper()
		// Alerts are made in the background: wait for the number, then see that it stays
		until(t, what, func() bool { return alerts() == n })
		time.Sleep(50 * time.Millisecond)
		if alerts() != n {
			t.Fatal(what, alerts())
		}
	}
	at := now()
	w.says(clara, at, `"message":"One",`+inGroup())
	expect("the first", 1)
	w.says(clara, at+1, `"message":"Two",`+inGroup())
	expect("the pause", 1)
	w.says(clara, at+2, `"message":"\ufffc look","mentions":[{"uuid":"`+anna+`","start":0,"length":1}],`+inGroup())
	expect("the mention", 2)
	w.says(clara, at+3, `"message":"Yes","quote":{"id":5,"authorUuid":"`+anna+`","text":"?"},`+inGroup())
	expect("the reply", 3)
	if err := w.anna().chats.choose(groupChat(family), false, true); err != nil {
		t.Fatal(err)
	}
	w.says(clara, at+4, `"message":"\ufffc","mentions":[{"uuid":"`+anna+`","start":0,"length":1}],`+inGroup())
	expect("a muted group", 3)
	w.says(ben, at+5, `"message":"Direct"`)
	expect("a direct chat", 4)
}

func TestLive(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	ctx := soon(t, 10*time.Second)
	c, _, err := websocket.Dial(ctx, strings.Replace(w.url, "http", "ws", 1)+"/api/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	_ = wsjson.Write(ctx, c, map[string]any{"token": watch.token, "after": -1})
	next := func(typ string) Live {
		t.Helper()
		for {
			var e Live
			if err := wsjson.Read(ctx, c, &e); err != nil {
				t.Fatal("waiting for ", typ, ": ", err)
			}
			if e.Type == typ {
				return e
			}
		}
	}
	next("hello")
	w.says(ben, now(), `"message":"Ping"`)
	if m := next("message").Message; m.Sender != "Ben Fischer" || m.Text != "Ping" || !m.DM || m.Catchup {
		t.Fatalf("%+v", m)
	}
	var open struct{ Focus *ChatView }
	watch.ok("GET", "/api/open", nil, &open)
	if open.Focus == nil || open.Focus.Name != "Ben Fischer" {
		t.Fatalf("%+v", open)
	}
	w.event(`{"sourceUuid":%q,"syncMessage":{"readMessages":[{"senderUuid":%q,"timestamp":%d}]}}`, anna, ben, must(w.anna().chats.last(personChat(ben), 1))[0].At)
	next("dismiss")
	open.Focus = nil
	if watch.ok("GET", "/api/open", nil, &open); open.Focus != nil {
		t.Fatal("opens on a chat that was read")
	}
}

func TestFindAndWrite(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	var res struct{ Found []Found }
	watch.ok("GET", "/api/find?q="+url.QueryEscape("message to Klara Schaefer"), nil, &res)
	if len(res.Found) != 1 || res.Found[0].Name != "Clara Schäfer" {
		t.Fatalf("%+v", res.Found)
	}
	if v := watch.view(res.Found[0].ID); v.Name != "Clara Schäfer" || len(v.Messages) != 0 {
		t.Fatalf("%+v", v)
	}
	watch.ok("POST", fmt.Sprintf("/api/chats/%d/send", res.Found[0].ID), map[string]any{"op": "watch-0001", "text": "Hi"}, nil)
	if to := w.signal.did("send")[0]["recipient"].([]string); !slices.Equal(to, []string{clara}) {
		t.Fatal(to)
	}
	if c := watch.chats(); len(c) != 1 || c[0].Name != "Clara Schäfer" {
		t.Fatalf("%+v", c)
	}
	watch.ok("GET", "/api/find?q=family", nil, &res)
	if len(res.Found) != 1 || res.Found[0].DM {
		t.Fatalf("%+v", res.Found)
	}
}

func TestRestartAndUnlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	w := newWorld(t, dir)
	if err := w.join(anna, annaNum, "en"); err != nil {
		t.Fatal(err)
	}
	w.says(ben, now(), `"message":"Hi"`)
	again := newWorld(t, dir)
	if again.anna() == nil {
		t.Fatal("forgotten after a restart")
	}
	watch := client{t: t, base: again.url, token: must(again.store.addDevice(anna, "watch", "Pebble"))}
	if len(watch.chats()) != 1 {
		t.Fatal("chats are gone")
	}
	if err := again.checkAccounts(); err != nil || again.anna() == nil {
		t.Fatal("dropped a good account", err)
	}
	again.signal.mu.Lock()
	again.signal.accounts = nil
	again.signal.mu.Unlock()
	if err := again.checkAccounts(); err != nil || again.anna() != nil {
		t.Fatal("still there", err)
	}
	if code, msg := watch.do("GET", "/api/chats", nil, nil); code != 401 || msg != "signed_out" {
		t.Fatal(code, msg)
	}
	if _, err := os.Stat(again.dbPath(anna)); err == nil {
		t.Fatal("the messages stay on the server")
	}
}

func TestDisconnect(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	page := browser(t, w)
	page.ok("POST", "/web/login/watch", map[string]string{"code": w.pairs.newClaim(anna, 1)}, nil)
	page.ok("POST", "/web/disconnect", map[string]string{}, nil)
	if gone := w.signal.did("deleteLocalAccountData"); len(gone) != 1 || gone[0]["account"] != annaNum {
		t.Fatal(gone)
	}
	if code, _ := watch.do("GET", "/api/chats", nil, nil); code != 403 {
		t.Fatal(code)
	}
}

// Two callers may number the same new chat at once, for example a notification and the watch asking for its list.
func TestChatHandleAtOnce(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	for chat := range 50 {
		var got [8]int64
		var errs [8]error
		var all sync.WaitGroup
		for i := range got {
			all.Go(func() { got[i], errs[i] = w.store.chatHandle(anna, groupChat(fmt.Sprint("new", chat))) })
		}
		all.Wait()
		for i := range got {
			if errs[i] != nil || got[i] != got[0] {
				t.Fatal(got, errs)
			}
		}
	}
}

func TestSetupPassword(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	page := browser(t, w)
	for _, path := range []string{"link", "code"} {
		if _, msg := page.do("POST", "/web/login/"+path, map[string]string{"number": annaNum, "password": "guess"}, nil); msg != "wrong_password" {
			t.Fatal(path, msg)
		}
	}
	if len(w.signal.did("startLink")) != 0 || len(w.signal.did("send")) != 0 {
		t.Fatal("did something without the password")
	}
	// Everybody allowed is here, so nobody else can take a place
	if _, msg := page.do("POST", "/web/login/link", map[string]string{"password": password}, nil); msg != "already_linked" {
		t.Fatal(msg)
	}
	// Strangers cannot use up anybody's tries
	for range 20 {
		page.do("POST", "/web/login/code", map[string]string{"secret": "made up", "code": "1"}, nil)
	}
	var asked struct{ Secret string }
	page.ok("POST", "/web/login/code", map[string]string{"number": annaNum, "password": password}, &asked)
	w.links.mu.Lock()
	code := w.links.codes[asked.Secret].code
	w.links.mu.Unlock()
	page.ok("POST", "/web/login/code", map[string]string{"secret": asked.Secret, "code": code}, nil)
}

func TestLinkedAnewStartsEmpty(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	w.says(ben, now(), `"message":"Private"`)
	w.signal.scan <- map[string]any{"number": annaNum, "aci": anna}
	if _, err := w.finishLink(w.ctx, "", "en"); err != nil {
		t.Fatal(err)
	}
	if c := must(w.anna().chats.recent()); len(c) != 0 || len(must(w.store.devices(anna))) != 0 {
		t.Fatal("a new link opens the old chats")
	}
}

func (w *world) file(name string, age time.Duration) (there func() bool) {
	p := filepath.Join(w.cfg.signalDir(), name)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, []byte("0123456789"), 0o600)
	_ = os.Chtimes(p, time.Now().Add(-age), time.Now().Add(-age))
	return func() bool { _, err := os.Stat(p); return err == nil }
}

func TestFilesNobodyNeeds(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	photo := func(id string, at int64) {
		w.says(ben, at, `"attachments":[{"contentType":"image/png","id":"`+id+`"}]`)
	}
	old, late := w.file("attachments/old.png", time.Hour), w.file("attachments/late.png", time.Hour)
	photo("old.png", now()-1000)
	photo("late.png", now())
	thumb, fresh, face := w.file("attachments/thumb.jpg", time.Hour), w.file("attachments/fresh.jpg", 0), w.file("avatars/ben", time.Hour)
	w.sweep(sweepGrace, maxFiles)
	if !old() || !late() || !fresh() || thumb() || face() {
		t.Fatal(old(), late(), fresh(), thumb(), face())
	}
	w.sweep(sweepGrace, 15) // room for one
	if old() || !late() {
		t.Fatal("not the oldest", old(), late())
	}
	big := w.file("attachments/big.png", 0)
	_ = os.Truncate(filepath.Join(w.cfg.signalDir(), "attachments/big.png"), maxPictureBytes+1)
	photo("big.png", now()+1)
	if big() {
		t.Fatal("keeps a picture too big to show")
	}
}

func TestNothingStaysAfterDisconnect(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	page := browser(t, w)
	page.http.Jar.SetCookies(must(url.Parse(w.url)), []*http.Cookie{{Name: w.cookieName(), Value: must(w.store.addDevice(anna, "web", ""))}})
	photo, thumb := w.file("attachments/a.png", 0), w.file("attachments/thumb.jpg", 0)
	w.says(ben, now(), `"message":"Wombat","attachments":[{"contentType":"image/png","id":"a.png"}]`)
	page.ok("POST", "/web/disconnect", nil, nil)
	if photo() || thumb() {
		t.Fatal("pictures stay")
	}
	for _, secret := range []string{"Wombat", annaNum, anna} {
		_ = filepath.Walk(w.cfg.DataDir, func(p string, i os.FileInfo, err error) error {
			if err == nil && !i.IsDir() && bytes.Contains(must(os.ReadFile(p)), []byte(secret)) {
				t.Error(secret, "is still in", p)
			}
			return nil
		})
	}
}

func TestDeletedTextIsGone(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	at := now()
	w.says(ben, at, `"message":"Xylophone"`)
	w.event(`{"sourceUuid":%q,"dataMessage":{"timestamp":%d,"remoteDelete":{"targetTimestamp":%d}}}`, ben, at+1, at)
	for _, suffix := range []string{"", "-wal"} {
		if b, _ := os.ReadFile(w.dbPath(anna) + suffix); bytes.Contains(b, []byte("Xylophone")) {
			t.Fatal("still in the database", suffix)
		}
	}
}

func TestRemovedDeviceStopsAtOnce(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	ctx := soon(t, 5*time.Second)
	c, _, err := websocket.Dial(ctx, strings.Replace(w.url, "http", "ws", 1)+"/api/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	_ = wsjson.Write(ctx, c, map[string]any{"token": watch.token, "after": -1})
	var e Live
	if err = wsjson.Read(ctx, c, &e); err != nil {
		t.Fatal(err)
	}
	page := browser(t, w)
	page.http.Jar.SetCookies(must(url.Parse(w.url)), []*http.Cookie{{Name: w.cookieName(), Value: must(w.store.addDevice(anna, "web", ""))}})
	stolen := must(w.store.addDevice(anna, "web", ""))
	page.ok("DELETE", fmt.Sprint("/web/devices/", must(w.store.devices(anna))[0].ID), nil, nil)
	for err == nil {
		err = wsjson.Read(ctx, c, &e)
	}
	if websocket.CloseStatus(err) != 4403 {
		t.Fatal(err)
	}
	page.ok("POST", "/web/logout/others", nil, nil)
	if w.store.deviceByToken(stolen) != nil {
		t.Fatal("the other browser is still signed in")
	}
	page.ok("GET", "/web/me", nil, nil)
}

func TestClockAhead(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	w.says(clara, now()+int64(100*24*time.Hour/time.Millisecond), `"message":"From the future"`)
	time.Sleep(5 * time.Millisecond)
	w.says(ben, now(), `"message":"Later"`)
	if c := watch.chats(); c[0].Name != "Ben Fischer" {
		t.Fatalf("%+v", c)
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter()
	for range 3 {
		l.ok("busy", 3, time.Hour)
	}
	for i := range maxLimited * 2 {
		l.ok(fmt.Sprint(i), 3, time.Hour)
		if i%1000 == 0 && l.ok("busy", 3, time.Hour) && i < 5000 {
			t.Fatal("forgot who is limited")
		}
	}
	if len(l.m) > maxLimited {
		t.Fatal(len(l.m))
	}
	b := &Bridge{cfg: &Config{}}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "[2001:db8::1]:1"
	one := b.clientIP(r)
	r.RemoteAddr = "[2001:db8::ffff:2]:1"
	if b.clientIP(r) != one {
		t.Fatal("one network counts as many")
	}
}

func TestSignedOutBrowserIsNotNotified(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	sub := func(name string) (*Device, *webpush.Subscription) {
		return w.store.deviceByToken(must(w.store.addDevice(anna, "web", ""))),
			&webpush.Subscription{Endpoint: "https://web.push.apple.com/" + name, Keys: webpush.Keys{Auth: "a", P256dh: "b"}}
	}
	mine, a := sub("mine")
	other, b := sub("other")
	if err := errors.Join(w.push.subscribe(anna, mine.ID, a), w.push.subscribe(anna, other.ID, b), w.store.endOtherSessions(anna, mine.ID)); err != nil {
		t.Fatal(err)
	}
	if l := w.push.list(anna); len(l) != 1 || l[0].Endpoint != a.Endpoint {
		t.Fatal(l)
	}
	_ = w.store.removeDevice(anna, mine.ID)
	if len(w.push.list(anna)) != 0 {
		t.Fatal("still notified after signing out")
	}
}

func TestLeavingDoesNotHarmOthers(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	w.cfg.Accounts = append(w.cfg.Accounts, "+492")
	if err := w.join(ben, "+492", "en"); err != nil {
		t.Fatal(err)
	}
	photo := w.file("attachments/shared.png", 0)
	msg := json.RawMessage(fmt.Sprintf(`{"sourceUuid":%q,"dataMessage":{"timestamp":%d,"attachments":[{"contentType":"image/png","id":"shared.png"}],%s}}`, clara, now(), inGroup()))
	w.signal.receive(annaNum, msg)
	w.signal.receive("+492", msg)
	old := w.anna()
	w.dropAccount(old, true)
	if !photo() {
		t.Fatal("deleted a picture Ben still has")
	}
	// Dropping the old account late must not touch a new link
	if err := w.join(anna, annaNum, "en"); err != nil {
		t.Fatal(err)
	}
	w.dropAccount(old, true)
	if w.anna() == nil || w.store.getKV("number/"+anna) == "" {
		t.Fatal("a new link was deleted")
	}
	w.dropAccount(w.account(ben), true)
	if photo() {
		t.Fatal("nobody needs it any more")
	}
}

func TestDownload(t *testing.T) {
	t.Parallel()
	w, _ := linked(t)
	var app bytes.Buffer
	z := zip.NewWriter(&app)
	_, _ = must(z.Create("pebble-js-app.js")).Write([]byte("x='" + serverPlaceholder + "'"))
	_ = z.Close()
	_ = os.WriteFile(filepath.Join(w.cfg.Downloads, "signal-pebble.pbw"), app.Bytes(), 0o600)
	_ = os.WriteFile(filepath.Join(w.cfg.Downloads, "signal-pebble.apk"), []byte("apk"), 0o600)
	get := func(name string) []byte {
		res := must(http.Get(w.url + "/get/" + name))
		defer res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatal(name, res.Status)
		}
		return must(io.ReadAll(res.Body))
	}
	for range 2 {
		got := get("signal-pebble.pbw")
		z := must(zip.NewReader(bytes.NewReader(got), int64(len(got))))
		if js := string(must(io.ReadAll(must(z.File[0].Open())))); js != "x='http://bridge.test'" {
			t.Fatal(js)
		}
	}
	if string(get("signal-pebble.apk")) != "apk" {
		t.Fatal("wrong file")
	}
}

func TestSlowSendGoesOn(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	w.patience = 50 * time.Millisecond
	w.says(ben, now(), `"message":"Hi"`)
	id := watch.chats()[0].ID
	path := fmt.Sprintf("/api/chats/%d/send", id)
	w.signal.mu.Lock()
	w.signal.hold = make(chan struct{})
	w.signal.mu.Unlock()
	in := map[string]any{"op": "watch-0001", "text": "Yes"}
	// The phone hangs up, and asks again twice
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	req := must(http.NewRequestWithContext(ctx, "POST", w.url+path, bytes.NewReader(must(json.Marshal(in)))))
	req.Header.Set("Authorization", "Bearer "+watch.token)
	if res, err := http.DefaultClient.Do(req); err == nil {
		res.Body.Close()
		t.Fatal("did not wait")
	}
	for range 2 {
		if code, _ := watch.do("POST", path, in, nil); code != 504 {
			t.Fatal(code)
		}
	}
	close(w.signal.hold)
	watch.ok("POST", path, in, nil)
	if n := len(w.signal.did("send")); n != 1 {
		t.Fatal("sent", n, "times")
	}
	if m := watch.view(id).Messages; len(m) != 2 || m[1].Text != "Yes" {
		t.Fatalf("%+v", m)
	}
	until(t, "the chat to be read", func() bool { return len(w.signal.did("sendReceipt")) == 1 })
}

func TestSecretFromFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "password")
	_ = os.WriteFile(file, []byte("0123456789abcdef\n"), 0o600)
	for k, v := range map[string]string{"BASE_URL": "https://x.org", "ALLOWED_ACCOUNTS": anna, "SETUP_PASSWORD_FILE": file,
		"MASTER_KEY": base64.StdEncoding.EncodeToString(make([]byte, 32))} {
		t.Setenv(k, v)
	}
	if c, err := loadConfig(); err != nil || c.Password != "0123456789abcdef" || !c.allowed("", anna) {
		t.Fatal(err)
	}
	t.Setenv("SETUP_PASSWORD_FILE", file+"x")
	if _, err := loadConfig(); err == nil {
		t.Fatal("no word about the missing file")
	}
}
