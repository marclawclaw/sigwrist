package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

//go:embed all:web
var webFiles embed.FS

// limiter allows n attempts per key and time span.
type limiter struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

func newLimiter() *limiter { return &limiter{m: map[string][]time.Time{}} }

const maxLimited = 10_000

// makeRoom forgets who has not come back for the longest time.
func (l *limiter) makeRoom() {
	keys := slices.Collect(maps.Keys(l.m))
	slices.SortFunc(keys, func(a, b string) int { return l.m[a][len(l.m[a])-1].Compare(l.m[b][len(l.m[b])-1]) })
	for _, k := range keys[:len(keys)/4] {
		delete(l.m, k)
	}
}

func (l *limiter) ok(key string, n int, span time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.m) >= maxLimited {
		l.makeRoom()
	}
	var recent []time.Time
	for _, t := range l.m[key] {
		if time.Since(t) < span {
			recent = append(recent, t)
		}
	}
	if len(recent) >= n {
		l.m[key] = recent
		return false
	}
	l.m[key] = append(recent, time.Now())
	return true
}

// pairings are watches that show a code and wait for somebody to type it on the web page.
type pairing struct {
	code, name, token string
	at                time.Time
}

type pairings struct {
	mu       sync.Mutex
	bySecret map[string]*pairing
	claims   map[string]claim // one-time links for the Android app and for the settings of a watch
}

type claim struct {
	user  UserID
	at    time.Time
	watch int64 // opens a web session for this watch; 0 connects the Android app
}

const pairingLife = 10 * time.Minute

func newPairings() *pairings {
	return &pairings{bySecret: map[string]*pairing{}, claims: map[string]claim{}}
}

func (p *pairings) start(name string) (code, secret string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	used := map[string]bool{}
	for s, w := range p.bySecret {
		if time.Since(w.at) > pairingLife {
			delete(p.bySecret, s)
		} else {
			used[w.code] = true
		}
	}
	if len(p.bySecret) > 1000 {
		return "", ""
	}
	for code == "" || used[code] {
		n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
		code = fmt.Sprintf("%06d", n)
	}
	secret = randomToken()
	p.bySecret[secret] = &pairing{code: code, name: name, at: time.Now()}
	return
}

// poll returns the watch's token once the code was entered, and then forgets it.
func (p *pairings) poll(secret string) (token string, known bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.bySecret[secret]
	if w == nil || time.Since(w.at) > pairingLife {
		return "", false
	}
	if w.token != "" {
		delete(p.bySecret, secret)
	}
	return w.token, true
}

func (p *pairings) link(code string, create func(name string) (string, error)) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, w := range p.bySecret {
		if w.code == code && w.token == "" && time.Since(w.at) < pairingLife {
			token, err := create(w.name)
			w.token = token
			return err
		}
	}
	return userError("code_unknown")
}

func (p *pairings) newClaim(user UserID, watch int64) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, c := range p.claims {
		if time.Since(c.at) > pairingLife {
			delete(p.claims, k)
		}
	}
	code := randomToken()
	p.claims[hashToken(code)] = claim{user, time.Now(), watch}
	return code
}

func (p *pairings) claim(code string, forWatch bool) (claim, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.claims[hashToken(code)]
	delete(p.claims, hashToken(code))
	return c, ok && time.Since(c.at) < pairingLife && (c.watch != 0) == forWatch
}

// --- plumbing ---

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func (b *Bridge) fail(w http.ResponseWriter, r *http.Request, err error) {
	status, msg := http.StatusInternalServerError, "internal"
	var ue userError
	switch {
	case errors.As(err, &ue):
		status, msg = http.StatusBadRequest, string(ue)
		if ue == "slow_down" {
			status = http.StatusTooManyRequests
		} else if ue == "signed_out" {
			status = http.StatusUnauthorized
		} else if ue == "not_ready" {
			status = http.StatusConflict
		}
	case errors.Is(err, errNotFound):
		status, msg = http.StatusNotFound, "not_found"
	case errors.Is(err, errPending):
		status, msg = http.StatusGatewayTimeout, "pending"
	case errors.Is(err, context.Canceled):
		return
	default:
		b.log.Err(err).Str("path", r.URL.Path).Msg("Request failed")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// clientIP says who is asking, for the limits. Everybody with IPv6 has a whole /64 of addresses, so that counts as one.
func (b *Bridge) clientIP(r *http.Request) string {
	ip := b.address(r)
	if a, err := netip.ParseAddr(ip); err == nil && a.Is6() && !a.Is4In6() {
		if net, err := a.WithZone("").Prefix(64); err == nil {
			return net.String()
		}
	}
	return ip
}

func (b *Bridge) address(r *http.Request) string {
	if b.cfg.TrustProxy {
		// The last entry is the one our own proxy added.
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
			return ip
		}
	}
	if !b.cfg.TrustProxy && r.Header.Get("X-Forwarded-For") != "" {
		b.warned.Do(func() {
			b.log.Warn().Msg("Requests come through a proxy, so all visitors share one limit. If it is yours, set TRUST_PROXY=true")
		})
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func body[T any](r *http.Request) (v T, err error) {
	if err = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(&v); err != nil {
		err = userError("bad_request")
	}
	return
}

// free is for requests that need a long secret anyway. A limit would only let strangers lock people out.
func (b *Bridge) free(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			b.fail(w, r, err)
		}
	}
}

type handler func(w http.ResponseWriter, r *http.Request) error

func (b *Bridge) open(attempts int, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !b.limit.ok(r.Method+r.URL.Path+" "+b.clientIP(r), attempts, 5*time.Minute) {
			b.fail(w, r, userError("slow_down"))
			return
		}
		if err := h(w, r); err != nil {
			b.fail(w, r, err)
		}
	}
}

func (b *Bridge) cookieName() string {
	if b.cfg.BaseURL.Scheme == "https" {
		return "__Host-session"
	}
	return "session"
}

func (b *Bridge) setSession(w http.ResponseWriter, value string, life time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: b.cookieName(), Value: value, Path: "/", MaxAge: int(life.Seconds()),
		HttpOnly: true, Secure: b.cfg.BaseURL.Scheme == "https", SameSite: http.SameSiteLaxMode})
}

// web handles requests from the signed-in web page. There is no account if Signal ended the link.
func (b *Bridge) web(h func(w http.ResponseWriter, r *http.Request, d *Device, a *Account) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var d *Device
		if c, err := r.Cookie(b.cookieName()); err == nil {
			d = b.store.deviceByToken(c.Value)
		}
		if d == nil || d.Kind != "web" || !b.allowed(d.User) {
			b.fail(w, r, userError("signed_out"))
			return
		}
		a := b.account(d.User)
		if a == nil {
			b.fail(w, r, userError("signed_out"))
			return
		}
		if err := h(w, r, d, a); err != nil {
			b.fail(w, r, err)
		}
	}
}

func bearer(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}

// ready says why an account cannot serve a watch right now, or nil.
func (a *Account) ready() error {
	if a == nil {
		return userError("signed_out")
	}
	return nil
}

// device handles requests from watches and the Android app.
func (b *Bridge) device(h func(w http.ResponseWriter, r *http.Request, a *Account) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d := b.store.deviceByToken(bearer(r))
		if d == nil || d.Kind == "web" || !b.allowed(d.User) {
			// Not the same as signed_out: this device was removed and has to be linked again.
			w.WriteHeader(http.StatusForbidden)
			return
		}
		a := b.account(d.User)
		if err := a.ready(); err != nil {
			b.fail(w, r, err)
			return
		}
		if err := h(w, r, a); err != nil {
			b.fail(w, r, err)
		}
	}
}

func (b *Bridge) chatOf(r *http.Request, a *Account) (int64, ChatID, error) {
	handle, err := strconv.ParseInt(r.PathValue("chat"), 10, 64)
	if err != nil {
		return 0, "", errNotFound
	}
	room, err := b.store.chatRoom(a.User, handle)
	if err != nil {
		return 0, "", errNotFound
	}
	return handle, room, nil
}

func (b *Bridge) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	static, _ := fs.Sub(webFiles, "web")
	m.Handle("GET /", http.FileServerFS(static))

	m.HandleFunc("GET /get/{file}", b.download)

	// Linking a Signal account, and signing in again with a code
	m.HandleFunc("POST /web/login/link", b.free(func(w http.ResponseWriter, r *http.Request) error {
		in, err := body[struct{ Lang, Password string }](r)
		if err != nil {
			return err
		}
		if err = b.passwordOK(r.Context(), in.Password); err != nil {
			return err
		}
		picture, secret, err := b.startLink(r.Context(), in.Lang)
		if err == nil {
			reply(w, map[string]any{"qr": picture, "secret": secret, "expires": int(linkLife.Seconds())})
		}
		return err
	}))
	m.HandleFunc("POST /web/login/linked", b.free(func(w http.ResponseWriter, r *http.Request) error {
		in, err := body[struct{ Secret string }](r)
		if err != nil {
			return err
		}
		user, done, err := b.links.linked(in.Secret)
		if err != nil {
			return err
		}
		if done {
			err = b.startSession(w, user, "")
		}
		if err == nil {
			reply(w, map[string]bool{"done": done})
		}
		return err
	}))
	m.HandleFunc("POST /web/login/code", b.free(func(w http.ResponseWriter, r *http.Request) error {
		in, err := body[struct{ Number, Password, Secret, Code string }](r)
		if err != nil {
			return err
		}
		if in.Secret == "" {
			if err = b.passwordOK(r.Context(), in.Password); err == nil {
				reply(w, map[string]string{"secret": b.sendCode(in.Number)})
			}
			return err
		}
		user, err := b.checkCode(in.Secret, in.Code)
		if err == nil {
			err = b.startSession(w, user, "")
		}
		if err == nil {
			reply(w, map[string]bool{"ok": true})
		}
		return err
	}))
	// From the settings in the Pebble app: the watch is connected already, so nobody has to sign in again
	m.HandleFunc("POST /web/login/watch", b.free(func(w http.ResponseWriter, r *http.Request) error {
		in, err := body[struct{ Code string }](r)
		if err != nil {
			return err
		}
		c, ok := b.pairs.claim(in.Code, true)
		if !ok {
			return userError("code_unknown")
		}
		if err = b.startSession(w, c.user, openedBy(c.watch)); err == nil {
			reply(w, map[string]bool{"ok": true})
		}
		return err
	}))

	// Web page
	m.HandleFunc("GET /web/me", b.web(b.webMe))
	m.HandleFunc("GET /web/chats", b.web(func(w http.ResponseWriter, _ *http.Request, _ *Device, a *Account) error {
		chats, err := a.choices()
		if err == nil {
			reply(w, map[string]any{"chats": chats})
		}
		return err
	}))
	m.HandleFunc("POST /web/chats/{chat}", b.web(func(w http.ResponseWriter, r *http.Request, _ *Device, a *Account) error {
		_, chat, err := b.chatOf(r, a)
		if err != nil {
			return err
		}
		in, err := body[struct{ Choice string }](r)
		if err != nil {
			return err
		}
		switch in.Choice {
		case asInSignal, choiceNormal, choiceFavourite, choiceMuted:
		default:
			return userError("bad_request")
		}
		if err = a.chats.choose(chat, in.Choice); err == nil {
			a.tell("chat", chat)
			reply(w, map[string]bool{"ok": true})
		}
		return err
	}))
	m.HandleFunc("POST /web/link", b.web(func(w http.ResponseWriter, r *http.Request, _ *Device, a *Account) error {
		if !b.limit.ok("link "+string(a.User), 10, 5*time.Minute) {
			return userError("slow_down")
		}
		in, err := body[struct{ Code string }](r)
		if err != nil {
			return err
		}
		code := strings.Map(func(c rune) rune {
			if c < '0' || c > '9' {
				return -1
			}
			return c
		}, in.Code)
		err = b.pairs.link(code, func(name string) (string, error) { return b.store.addDevice(a.User, "watch", name) })
		if err == nil {
			reply(w, map[string]bool{"ok": true})
		}
		return err
	}))
	m.HandleFunc("POST /web/phone", b.web(func(w http.ResponseWriter, _ *http.Request, _ *Device, a *Account) error {
		reply(w, map[string]string{"code": b.pairs.newClaim(a.User, 0)})
		return nil
	}))
	m.HandleFunc("DELETE /web/devices/{id}", b.web(func(w http.ResponseWriter, r *http.Request, _ *Device, a *Account) error {
		n, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			return errNotFound
		}
		if err = b.store.removeDevice(a.User, n); err == nil {
			b.hub.publish(a.User, Live{Type: liveCheck})
			reply(w, map[string]bool{"ok": true})
		}
		return err
	}))
	m.HandleFunc("POST /web/settings", b.web(b.webSettings))
	m.HandleFunc("POST /web/push", b.web(func(w http.ResponseWriter, r *http.Request, d *Device, a *Account) error {
		in, err := body[webpush.Subscription](r)
		if err != nil {
			return err
		}
		if err = b.push.subscribe(a.User, d.ID, &in); err != nil {
			return userError("push_unknown")
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	}))
	m.HandleFunc("POST /web/push/remove", b.web(func(w http.ResponseWriter, r *http.Request, _ *Device, a *Account) error {
		in, err := body[struct{ Endpoint string }](r)
		if err != nil {
			return err
		}
		if err = b.push.unsubscribe(a.User, in.Endpoint); err == nil {
			reply(w, map[string]bool{"ok": true})
		}
		return err
	}))
	m.HandleFunc("POST /web/test", b.web(b.webTest))
	m.HandleFunc("POST /web/logout", b.web(func(w http.ResponseWriter, _ *http.Request, d *Device, a *Account) error {
		b.setSession(w, "", -time.Second)
		err := b.store.removeDevice(a.User, d.ID)
		reply(w, map[string]bool{"ok": err == nil})
		return nil
	}))
	m.HandleFunc("POST /web/logout/others", b.web(func(w http.ResponseWriter, _ *http.Request, d *Device, a *Account) error {
		err := b.store.endOtherSessions(a.User, d.ID)
		if err == nil {
			reply(w, map[string]bool{"ok": true})
		}
		return err
	}))
	m.HandleFunc("POST /web/disconnect", b.web(func(w http.ResponseWriter, r *http.Request, _ *Device, a *Account) error {
		// Deletes the keys of this linked device and everything the bridge knows about this person.
		if err := b.forgetSignal(a.signalName()); err != nil {
			a.log.Err(err).Msg("Cannot delete the keys of the linked device")
			return userError("disconnect_failed")
		}
		b.dropAccount(a, true)
		b.setSession(w, "", -time.Second)
		reply(w, map[string]bool{"ok": true})
		return nil
	}))

	// Linking a watch or phone
	m.HandleFunc("POST /api/pair", b.open(30, func(w http.ResponseWriter, r *http.Request) error {
		in, err := body[struct{ Name string }](r)
		if err != nil {
			return err
		}
		code, secret := b.pairs.start(shorten(strings.TrimSpace(in.Name), 40))
		if code == "" {
			return userError("slow_down")
		}
		reply(w, map[string]any{"code": code, "secret": secret, "url": b.cfg.BaseURL.Host, "expires": int(pairingLife.Seconds())})
		return nil
	}))
	m.HandleFunc("GET /api/pair", b.free(func(w http.ResponseWriter, r *http.Request) error {
		token, known := b.pairs.poll(bearer(r))
		if !known {
			return errNotFound
		}
		reply(w, map[string]string{"token": token})
		return nil
	}))
	m.HandleFunc("POST /api/claim", b.free(func(w http.ResponseWriter, r *http.Request) error {
		in, err := body[struct{ Code, Name string }](r)
		if err != nil {
			return err
		}
		c, ok := b.pairs.claim(in.Code, false)
		if !ok {
			return userError("code_unknown")
		}
		token, err := b.store.addDevice(c.user, "android", shorten(in.Name, 40))
		if err == nil {
			reply(w, map[string]any{"token": token, "user": c.user})
		}
		return err
	}))

	// Watch and phone
	m.HandleFunc("GET /api/open", b.device(b.apiOpen))
	m.HandleFunc("GET /api/chats", b.device(func(w http.ResponseWriter, r *http.Request, a *Account) error {
		chats, err := a.chatList(20)
		if err == nil {
			reply(w, map[string]any{"chats": watchChats(r, chats)})
		}
		return err
	}))
	m.HandleFunc("GET /api/find", b.device(func(w http.ResponseWriter, r *http.Request, a *Account) error {
		found, err := a.find(shorten(r.URL.Query().Get("q"), 100))
		if err != nil {
			return err
		}
		for i := range found {
			found[i].Name, found[i].Detail = forWatch(found[i].Name, latin(r)), forWatch(found[i].Detail, latin(r))
		}
		reply(w, map[string]any{"found": found})
		return nil
	}))
	m.HandleFunc("GET /api/chats/{chat}", b.device(func(w http.ResponseWriter, r *http.Request, a *Account) error {
		if test := b.hub.test(a.User, false); r.PathValue("chat") == "0" && test != nil {
			reply(w, testView(test))
			return nil
		}
		handle, room, err := b.chatOf(r, a)
		if err != nil {
			return err
		}
		v, err := a.chatView(handle, room)
		if err == nil {
			reply(w, v.forWatch(r))
		}
		return err
	}))
	m.HandleFunc("GET /api/chats/{chat}/picture/{msg}", b.device(b.apiPicture))
	// What the message replies to
	m.HandleFunc("GET /api/chats/{chat}/original/{msg}", b.device(func(w http.ResponseWriter, r *http.Request, a *Account) error {
		_, room, err := b.chatOf(r, a)
		if err != nil {
			return err
		}
		msg, err := strconv.ParseInt(r.PathValue("msg"), 10, 64)
		if err != nil {
			return errNotFound
		}
		first, err := a.original(room, msg)
		if err == nil {
			reply(w, first.forWatch(r))
		}
		return err
	}))
	m.HandleFunc("POST /api/session", b.device(func(w http.ResponseWriter, r *http.Request, a *Account) error {
		d := b.store.deviceByToken(bearer(r))
		if d == nil || d.Kind != "watch" {
			return errNotFound
		}
		reply(w, map[string]string{"code": b.pairs.newClaim(a.User, d.ID)})
		return nil
	}))
	m.HandleFunc("POST /api/chats/{chat}/send", b.device(b.apiSend))
	m.HandleFunc("POST /api/chats/{chat}/read", b.device(func(w http.ResponseWriter, r *http.Request, a *Account) error {
		_, room, err := b.chatOf(r, a)
		if err != nil {
			return err
		}
		in, err := body[struct{ Msg int64 }](r)
		if err != nil {
			return err
		}
		// The Pebble app may hang up as soon as the watch app closes. Signal has to know anyway.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 25*time.Second)
		defer cancel()
		if err = a.markRead(ctx, room, in.Msg); err == nil {
			reply(w, map[string]bool{"ok": true})
		}
		return err
	}))
	m.HandleFunc("GET /api/inbox", b.device(b.apiInbox))
	m.HandleFunc("GET /api/ws", b.apiLive)

	csrf := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
			"connect-src 'self'; manifest-src 'self'; worker-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			// Tokens in headers, no cookies: any origin may ask. The watch's phone code runs in a
			// web view with an origin of its own.
			h.Set("Access-Control-Allow-Origin", "*")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Allow-Methods", "GET, POST")
			h.Set("Access-Control-Max-Age", "86400")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			m.ServeHTTP(w, r)
			return
		}
		h.Set("Cache-Control", "no-cache")
		csrf.Handler(m).ServeHTTP(w, r)
	})
}

func (b *Bridge) startSession(w http.ResponseWriter, user UserID, name string) error {
	token, err := b.store.addDevice(user, "web", name)
	if err == nil {
		b.setSession(w, token, webSessionLife)
	}
	return err
}

// --- web page ---

func (b *Bridge) webMe(w http.ResponseWriter, _ *http.Request, d *Device, a *Account) error {
	devices, err := b.store.devices(a.User)
	if err != nil {
		return err
	}
	push := b.push.list(a.User)
	if push == nil {
		push = []pushStatus{}
	}
	reply(w, map[string]any{
		"user": a.signalName(), "connected": b.signal.up(), "devices": devices, "push": push, "sessions": b.store.otherSessions(a.User, d.ID),
		"plugin": b.hub.pluginActive(a.User), "files": b.downloads(), "settings": b.store.settings(a.User), "vapid": b.push.public,
	})
	return nil
}

func (b *Bridge) webSettings(w http.ResponseWriter, r *http.Request, _ *Device, a *Account) error {
	raw, err := body[json.RawMessage](r)
	if err != nil {
		return err
	}
	in := b.store.settings(a.User) // a page opened before an update does not know all of them
	if json.Unmarshal(raw, &in) != nil {
		return userError("bad_request")
	}
	if in.Groups != groupsAll && in.Groups != groupsMentions {
		in.Groups = groupsPause
	}
	if in.Lang != "de" {
		in.Lang = "en"
	}
	in.Quick = tidy(in.Quick, 10, 100)
	in.Reactions = tidy(in.Reactions, 6, 8)
	if len(in.Quick) == 0 || len(in.Reactions) == 0 {
		return userError("settings_empty")
	}
	if err = b.store.saveSettings(a.User, in); err == nil {
		b.hub.publish(a.User, Live{Type: "settings"})
		reply(w, in)
	}
	return err
}

func tidy(in []string, count, length int) (out []string) {
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && len(out) < count {
			out = append(out, shorten(s, length))
		}
	}
	return
}

// testChat is a chat that does not exist: replies to the test message go nowhere.
const testChat = 0

// webTest sends a pretend message through the real channels.
func (b *Bridge) webTest(w http.ResponseWriter, _ *http.Request, _ *Device, a *Account) error {
	if err := a.ready(); err != nil {
		return err
	}
	if !b.limit.ok("test "+string(a.User), 10, time.Minute) {
		return userError("slow_down")
	}
	s := b.store.settings(a.User)
	in := &Incoming{Chat: testChat, ChatName: "Sigwrist", DM: true, Sender: "Sigwrist", Text: "This is a test. Reply if you like, nobody will get it.",
		At: now(), Popup: s.Popups, Quick: s.Quick, Reactions: s.Reactions}
	if s.Lang == "de" {
		in.Text = "Das ist ein Test. Antworte ruhig, es geht an niemanden."
	}
	b.hub.setTest(a.User, in)
	b.hub.publish(a.User, Live{Type: "message", Chat: in.Chat, Message: in})
	reply(w, map[string]int{"push": b.push.send(a.User, pushNote{Title: in.Sender, Body: in.Text, Tag: "test"})})
	return nil
}

// --- watch and phone ---

type ChatView struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	DM        bool      `json:"dm"`
	Unread    bool      `json:"unread"`
	Quiet     bool      `json:"quiet,omitempty"` // the watch shows it without vibrating
	Messages  []Message `json:"messages"`
	Quick     []string  `json:"quick"`
	Reactions []string  `json:"reactions"`
}

// latin says whether a watch has only Latin letters, which is so without a language pack.
func latin(r *http.Request) bool { return r.URL.Query().Get("latin") == "1" }

func watchChats(r *http.Request, chats []Chat) []Chat {
	for i := range chats {
		chats[i].Name, chats[i].Preview = forWatch(chats[i].Name, latin(r)), forWatch(chats[i].Preview, latin(r))
	}
	return chats
}

func (v *ChatView) forWatch(r *http.Request) *ChatView {
	v.Name = forWatch(v.Name, latin(r))
	for i := range v.Messages {
		v.Messages[i].forWatch(r)
	}
	return v
}

func (m *Message) forWatch(r *http.Request) *Message {
	if m.Picture != nil {
		m.Picture.Caption = forWatch(m.Picture.Caption, latin(r))
	}
	m.Rich = richForWatch(m.Rich, latin(r))
	m.Sender, m.Text, m.Reactions = forWatch(m.Sender, latin(r)), forWatch(m.Text, latin(r)), forWatch(m.Reactions, latin(r))
	return m
}

func testView(in *Incoming) *ChatView {
	return &ChatView{ID: testChat, Name: in.ChatName, DM: true, Quick: in.Quick, Reactions: in.Reactions,
		Messages: []Message{{ID: 1, Sender: in.Sender, Text: in.Text, At: in.At}}}
}

func (a *Account) chatView(handle int64, chat ChatID) (*ChatView, error) {
	info, err := a.chats.info(chat)
	if err != nil {
		return nil, err
	}
	msgs, err := a.messages(chat, 20)
	if err != nil {
		return nil, err
	}
	s := a.b.store.settings(a.User)
	return &ChatView{ID: handle, Name: a.name(info), DM: isDM(chat), Unread: info.Unread > 0, Messages: msgs, Quick: s.Quick, Reactions: s.Reactions}, nil
}

// Choice is a chat on the web page, where people can override how it is in Signal.
type Choice struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	Choice string  `json:"choice"`
	Signal *Synced `json:"signal"` // null if it is not known
}

// Synced is how a chat is in Signal.
type Synced struct {
	Pinned bool  `json:"pinned"`
	Muted  bool  `json:"muted"`
	Until  int64 `json:"until"` // when it is no longer muted, 0 for never
}

func (a *Account) choices() ([]Choice, error) {
	infos, err := a.chats.recent()
	if err != nil {
		return nil, err
	}
	out := []Choice{}
	for _, i := range infos {
		if i.Hidden || len(out) == 100 {
			continue
		}
		handle, err := a.b.store.chatHandle(a.User, i.ID)
		if err != nil {
			return nil, err
		}
		c := Choice{ID: handle, Name: a.name(i), Choice: i.Choice}
		if p := i.Phone; p != nil {
			c.Signal = &Synced{Pinned: p.Pinned, Muted: p.muted()}
			if c.Signal.Muted && p.MutedUntil < now()+10*365*24*time.Hour.Milliseconds() {
				c.Signal.Until = p.MutedUntil
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// How long after a notification the watchapp still opens straight on that chat.
const focusLife = 15 * time.Minute

// On an iPhone every message can open the watchapp, also one that should not notify. Then an alert older than
// this must not make the watch vibrate once more.
const focusFresh = 15 * time.Second

// apiOpen is the first thing a watch asks: the chat to show now, if any, and the list behind it.
func (b *Bridge) apiOpen(w http.ResponseWriter, r *http.Request, a *Account) error {
	out := map[string]any{"lang": b.store.settings(a.User).Lang}
	alerts, err := b.store.alertsAfter(a.User, 0, 10)
	if err != nil {
		return err
	}
	if test := b.hub.test(a.User, false); test != nil {
		out["focus"] = testView(test)
		alerts = nil
	}
	for i := len(alerts) - 1; i >= 0 && now()-alerts[i].At < focusLife.Milliseconds(); i-- {
		room, err := b.store.chatRoom(a.User, alerts[i].Chat)
		if err != nil {
			continue
		}
		if info, err := a.chats.info(room); err != nil || info.off() || info.Unread == 0 {
			continue // read in the meantime
		}
		if view, err := a.chatView(alerts[i].Chat, room); err == nil {
			view.Quiet = a.hushedAt.Load() > alerts[i].At && now()-alerts[i].At > focusFresh.Milliseconds()
			out["focus"] = view.forWatch(r)
			break
		}
	}
	chats, err := a.chatList(20)
	if err != nil {
		return err
	}
	out["chats"] = watchChats(r, chats)
	reply(w, out)
	return nil
}

func (b *Bridge) apiSend(w http.ResponseWriter, r *http.Request, a *Account) error {
	if r.PathValue("chat") == "0" {
		b.hub.endTest(a.User)
		reply(w, map[string]bool{"ok": true})
		return nil
	}
	in, err := body[struct {
		Op    string
		Text  string
		React string
		Msg   int64
		Reply bool // Text answers the message Msg
	}](r)
	if err != nil {
		return err
	}
	_, room, err := b.chatOf(r, a)
	if err != nil {
		return err
	}
	if len(in.Op) < 8 || len(in.Op) > 64 {
		return userError("bad_request")
	}
	var about *Entry
	if in.React != "" || in.Reply {
		if about, err = a.chats.entry(in.Msg); err != nil {
			return err
		} else if about.Chat != room {
			return errNotFound
		}
	}
	if in.React != "" {
		if err = a.sendReaction(r.Context(), in.Op, about, in.React); err != nil {
			return sendError(err)
		}
	} else if text := strings.TrimSpace(in.Text); text != "" {
		if err = a.sendText(r.Context(), in.Op, room, shorten(text, 2000), about); err != nil {
			return sendError(err)
		}
	} else {
		return userError("bad_request")
	}
	reply(w, map[string]bool{"ok": true})
	return nil
}

func sendError(err error) error {
	if errors.Is(err, errPending) {
		return err
	}
	return userError("send_failed")
}

// apiInbox is for the watch plugin, which cannot stay connected. after=-1 asks where to start.
func (b *Bridge) apiInbox(w http.ResponseWriter, r *http.Request, a *Account) error {
	q := r.URL.Query()
	after, err := strconv.ParseInt(q.Get("after"), 10, 64)
	if err != nil {
		return userError("bad_request")
	}
	if after < 0 {
		seq := b.store.lastSeq(a.User)
		b.hub.notePoll(a.User, seq)
		reply(w, map[string]any{"seq": seq, "unread": a.unread(), "messages": []any{}})
		return nil
	}
	b.hub.notePoll(a.User, after)
	if test := b.hub.test(a.User, true); test != nil {
		reply(w, map[string]any{"seq": after, "unread": a.unread(), "messages": []*Incoming{test}})
		return nil
	}
	live, cancel := b.hub.subscribe(a.User)
	defer cancel()
	wait, _ := strconv.Atoi(q.Get("wait"))
	timeout := time.After(time.Duration(min(max(wait, 0), 25)) * time.Second)
	for {
		alerts, err := b.store.alertsAfter(a.User, after, 5)
		if err != nil {
			return err
		}
		msgs := []*Incoming{}
		for _, rec := range alerts {
			after = max(after, rec.Seq)
			if in, err := a.incoming(rec); err == nil {
				msgs = append(msgs, in)
			}
		}
		if len(msgs) > 0 {
			if b.store.deviceByToken(bearer(r)) == nil { // removed while it waited
				w.WriteHeader(http.StatusForbidden)
				return nil
			}
			// The Android app does this job better, and an open watch app shows messages itself.
			quiet := b.hub.isOnline(a.User, "android") || (b.hub.isOnline(a.User, "watch") && b.hub.waitShown(a.User, after, 2*time.Second))
			for _, in := range msgs {
				in.Quiet = quiet
				in.ChatName, in.Sender, in.Text = forWatch(in.ChatName, latin(r)), forWatch(in.Sender, latin(r)), forWatch(in.Text, latin(r))
			}
			reply(w, map[string]any{"seq": after, "unread": a.unread(), "messages": msgs})
			return nil
		}
	wait:
		for {
			select {
			case e, ok := <-live:
				if !ok {
					return nil
				}
				if test := b.hub.test(a.User, true); test != nil {
					reply(w, map[string]any{"seq": after, "unread": a.unread(), "messages": []*Incoming{test}})
					return nil
				} else if e.Type == "message" {
					break wait
				}
			case <-timeout:
				reply(w, map[string]any{"seq": after, "unread": a.unread(), "messages": msgs})
				return nil
			case <-r.Context().Done():
				return nil
			}
		}
	}
}

// apiLive is the standing connection of the Android app and of an open watchapp.
// The first message carries the token, because web views cannot set headers here.
func (b *Bridge) apiLive(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // any origin, see routes
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(16 << 10)
	hello := struct {
		Token string `json:"token"`
		After int64  `json:"after"`
	}{After: -1}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	err = wsjson.Read(ctx, c, &hello)
	cancel()
	if err != nil {
		return
	}
	d := b.store.deviceByToken(hello.Token)
	if d == nil || d.Kind == "web" || !b.allowed(d.User) {
		_ = c.Close(4403, "unlinked")
		return
	}
	a := b.account(d.User)
	if a.ready() != nil {
		_ = c.Close(4401, "signed_out")
		return
	}
	live, stop := b.hub.subscribe(d.User)
	defer stop()
	b.hub.connected(d.User, d.Kind, 1)
	defer b.hub.connected(d.User, d.Kind, -1)
	ctx, cancel = context.WithCancel(r.Context())
	defer cancel()
	var heard atomic.Int64
	heard.Store(now())
	go func() {
		// The watch reports what it has shown, the phone answers pings.
		defer cancel()
		for {
			var in struct {
				Shown int64 `json:"shown"`
			}
			if wsjson.Read(ctx, c, &in) != nil {
				return
			}
			heard.Store(now())
			b.hub.ack(d.User, in.Shown)
		}
	}()
	write := func(e Live) error {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return wsjson.Write(ctx, c, e)
	}
	seq := b.store.lastSeq(d.User)
	if write(Live{Type: "hello", Seq: seq}) != nil {
		return
	}
	last := seq
	if hello.After >= 0 {
		alerts, _ := b.store.alertsAfter(d.User, hello.After, 20)
		for _, rec := range alerts {
			if in, err := a.incoming(rec); err == nil {
				if write(Live{Type: "message", Chat: rec.Chat, Message: in}) != nil {
					return
				}
			}
			last = max(last, rec.Seq)
		}
	}
	// A sleeping phone must not be woken too often, but networks forget connections that stay silent.
	// Its app wants to see the ping itself, to notice a dead connection.
	interval := 45 * time.Second
	if d.Kind == "android" {
		interval = 4 * time.Minute
	}
	ping := time.NewTicker(interval)
	defer ping.Stop()
	for {
		select {
		case e, ok := <-live:
			if !ok {
				return
			}
			if e.Type == liveCheck {
				if b.store.deviceByToken(hello.Token) == nil {
					_ = c.Close(4403, "unlinked")
					return
				} else if b.account(d.User) != a {
					_ = c.Close(4401, "signed_out")
					return
				}
				continue
			}
			if e.Message != nil && e.Message.Seq != 0 {
				if e.Message.Seq <= last {
					continue // already sent while catching up
				}
				last = e.Message.Seq
			}
			if write(e) != nil {
				return
			}
		case <-ping.C:
			// Linked devices can be removed at any time.
			if b.store.deviceByToken(hello.Token) == nil {
				_ = c.Close(4403, "unlinked")
				return
			}
			if d.Kind == "android" {
				if now()-heard.Load() > (2*interval+time.Minute).Milliseconds() || write(Live{Type: "ping"}) != nil {
					return
				}
				continue
			}
			pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			err := c.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}
