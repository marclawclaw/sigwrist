package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"
)

// The first sign-in links the bridge to a Signal account: the person scans a QR code with Signal on their phone.
// Afterwards a code sent to their own "Note to Self" is enough.

const (
	deviceName  = "Signal Pebble"
	linkLife    = 3 * time.Minute
	maxLinkings = 5 // at the same time, for everybody together
	codeLife    = 10 * time.Minute
	codeTries   = 5
)

type linking struct {
	at   time.Time
	user UserID // once it has worked
	err  error
	done bool
}

type signInCode struct {
	user  UserID // empty if the number is not here, which nobody is told
	code  string
	at    time.Time
	tries int
}

type links struct {
	mu    sync.Mutex
	open  map[string]*linking    // by the secret of the browser that waits for it
	codes map[string]*signInCode // by the secret of the browser that asked
}

// passwordOK checks the setup password. Whoever runs the bridge gives it to the people who may use it, so that
// strangers can neither start linking nor send codes. There is no limit on tries, as strangers could use that to lock
// people out: the password is long, and a wrong one takes a moment.
func (b *Bridge) passwordOK(ctx context.Context, password string) error {
	given, want := sha256.Sum256([]byte(strings.TrimSpace(password))), sha256.Sum256([]byte(b.cfg.Password))
	if b.cfg.Password != "" && subtle.ConstantTimeCompare(given[:], want[:]) == 1 {
		return nil
	}
	select {
	case <-ctx.Done():
	case <-time.After(wrongPasswordPause):
	}
	return userError("wrong_password")
}

const wrongPasswordPause = 500 * time.Millisecond

func newLinks() *links { return &links{open: map[string]*linking{}, codes: map[string]*signInCode{}} }

// startLink returns the picture of a QR code, and a secret to ask with whether it was scanned.
func (b *Bridge) startLink(ctx context.Context, lang string) (picture, secret string, err error) {
	if b.everybodyLinked() {
		_ = b.checkAccounts() // perhaps somebody has just removed this device on their phone
	}
	if b.everybodyLinked() {
		return "", "", userError("already_linked")
	}
	l := b.links
	l.mu.Lock()
	busy := 0
	for k, o := range l.open {
		if time.Since(o.at) > 2*linkLife {
			delete(l.open, k)
		} else if !o.done {
			busy++
		}
	}
	if busy >= maxLinkings {
		l.mu.Unlock()
		return "", "", userError("slow_down")
	}
	secret = randomToken()
	o := &linking{at: time.Now()}
	l.open[secret] = o
	l.mu.Unlock()
	finish := func(user UserID, err error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		o.user, o.err, o.done = user, err, true
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var res struct{ DeviceLinkURI string }
	if err = b.signal.call(ctx, "startLink", nil, &res); err != nil {
		finish("", err)
		b.log.Warn().Err(err).Msg("Cannot start linking")
		return "", "", userError("signal_unreachable")
	}
	code, err := qr.Encode(res.DeviceLinkURI, qr.M)
	if err != nil {
		finish("", err)
		return "", "", err
	}
	go func() {
		ctx, cancel := context.WithTimeout(b.ctx, linkLife)
		defer cancel()
		finish(b.finishLink(ctx, res.DeviceLinkURI, lang))
	}()
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG()), secret, nil
}

// everybodyLinked says whether each allowed account is here already.
func (b *Bridge) everybodyLinked() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, allowed := range b.cfg.Accounts {
		one := Config{Accounts: []string{allowed}}
		found := false
		for _, a := range b.accounts {
			found = found || one.allowed(a.number, a.User)
		}
		if !found {
			return false
		}
	}
	return true
}

func (b *Bridge) finishLink(ctx context.Context, uri, lang string) (UserID, error) {
	var res struct{ Number, ACI string }
	err := b.signal.call(ctx, "finishLink", map[string]any{"deviceLinkUri": uri, "deviceName": deviceName}, &res)
	var refused *signalError
	switch {
	case errors.As(err, &refused) && strings.Contains(refused.Message, "already exists"):
		return "", userError("already_linked")
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &refused) && strings.Contains(refused.Message, "timed out"):
		return "", userError("link_expired")
	case err != nil:
		b.log.Warn().Err(err).Msg("Linking failed")
		return "", userError("link_failed")
	}
	user := UserID(res.ACI)
	if user == "" || !b.cfg.allowed(res.Number, user) {
		b.log.Warn().Msg("Somebody who is not in ALLOWED_ACCOUNTS tried to link")
		name := res.Number
		if name == "" {
			name = res.ACI
		}
		if err = b.forgetSignal(name); err != nil {
			b.log.Err(err).Msg("Cannot delete the keys of an account that is not allowed")
		}
		return "", userError("user_not_allowed")
	}
	return user, b.join(user, res.Number, lang)
}

// join takes up an account that signal-cli knows.
func (b *Bridge) join(user UserID, number, lang string) error {
	b.members.Lock()
	defer b.members.Unlock()
	if old := b.account(user); old != nil {
		// signal-cli only links an account again if the old link has ended. What was stored under it is not shown to
		// whoever linked now, as the phone alone says which account it is.
		b.drop(old, true)
	}
	if err := b.store.setKV("number/"+string(user), number); err != nil {
		return err
	}
	if err := b.store.activateUser(user, lang); err != nil {
		return err
	}
	a, err := b.newAccount(user)
	if err != nil {
		return err
	}
	b.addAccount(a)
	a.begin()
	return nil
}

func (b *Bridge) forgetSignal(name string) error {
	ctx, cancel := context.WithTimeout(b.ctx, 30*time.Second)
	defer cancel()
	return b.signal.call(ctx, "deleteLocalAccountData", map[string]any{"account": name, "ignoreRegistered": true}, nil)
}

// linked says whether a QR code was scanned. The answer that it was comes only once.
func (l *links) linked(secret string) (user UserID, done bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	o := l.open[secret]
	if o == nil {
		return "", false, userError("link_expired")
	}
	if o.done {
		delete(l.open, secret)
	}
	return o.user, o.done, o.err
}

// --- signing in again ---

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, s)
}

func (b *Bridge) accountByNumber(number string) *Account {
	number = digits(number)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.accounts {
		if number != "" && digits(a.number) == number {
			return a
		}
	}
	return nil
}

// sendCode sends a code to somebody's own chat, and returns the secret that has to come with it. Nothing in the
// answer tells whether the number is known.
func (b *Bridge) sendCode(number string) (secret string) {
	secret = randomToken()
	n, _ := rand.Int(rand.Reader, big.NewInt(100_000_000))
	c := &signInCode{code: fmt.Sprintf("%08d", n), at: time.Now()}
	a := b.accountByNumber(number)
	if a != nil && b.limit.ok("code "+string(a.User), 3, 10*time.Minute) {
		c.user = a.User
		go a.sendCode(c.code)
	}
	b.links.mu.Lock()
	defer b.links.mu.Unlock()
	for k, old := range b.links.codes {
		if time.Since(old.at) > codeLife {
			delete(b.links.codes, k)
		}
	}
	b.links.codes[secret] = c
	return secret
}

func (a *Account) sendCode(code string) {
	text := "Signal Pebble: your sign-in code is " + code[:4] + " " + code[4:] + ". If you didn’t ask for it, ignore this message."
	if a.b.store.settings(a.User).Lang == "de" {
		text = "Signal Pebble: Dein Anmeldecode ist " + code[:4] + " " + code[4:] + ". Falls du ihn nicht angefordert hast, ignoriere diese Nachricht."
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	if err := a.call(ctx, "send", map[string]any{"noteToSelf": true, "message": text}, nil); err != nil {
		a.log.Warn().Err(err).Msg("Cannot send a sign-in code")
	}
}

func (b *Bridge) checkCode(secret, code string) (UserID, error) {
	b.links.mu.Lock()
	defer b.links.mu.Unlock()
	c := b.links.codes[secret]
	if c == nil {
		return "", userError("wrong_code")
	}
	if c.tries++; c.tries > codeTries || time.Since(c.at) > codeLife {
		delete(b.links.codes, secret)
		return "", userError("wrong_code")
	}
	if c.user == "" || subtle.ConstantTimeCompare([]byte(c.code), []byte(digits(code))) != 1 {
		return "", userError("wrong_code")
	}
	delete(b.links.codes, secret)
	return c.user, nil
}
