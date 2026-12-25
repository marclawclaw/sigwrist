package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/SherClockHolmes/webpush-go"
)

// Push sends Web Push notifications, for people whose Signal app does not notify them.
type Push struct {
	b      *Bridge
	public string
	secret string
	client *http.Client
}

// Only real push services: the bridge sends requests to these addresses, so a signed-in person
// must not be able to point it at other networks.
var pushHosts = []string{"fcm.googleapis.com", "android.googleapis.com", "web.push.apple.com", "updates.push.services.mozilla.com"}
var pushSuffixes = []string{".push.apple.com", ".notify.windows.com"}

func newPush(b *Bridge) (*Push, error) {
	raw, err := b.store.secret("vapid", func() ([]byte, error) {
		private, public, err := webpush.GenerateVAPIDKeys()
		return []byte(private + " " + public), err
	})
	if err != nil {
		return nil, err
	}
	private, public, _ := strings.Cut(string(raw), " ")
	return &Push{b: b, public: public, secret: private, client: &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("push services do not redirect") },
	}}, nil
}

func (p *Push) allowed(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || len(endpoint) > 1024 || u.User != nil {
		return false
	}
	if slices.Contains(p.b.cfg.PushHosts, u.Scheme+"://"+u.Host) {
		return true
	}
	return u.Scheme == "https" && u.Port() == "" && (slices.Contains(pushHosts, u.Host) ||
		slices.ContainsFunc(pushSuffixes, func(s string) bool { return strings.HasSuffix(u.Host, s) }))
}

func (p *Push) subscribe(user UserID, device int64, sub *webpush.Subscription) error {
	if !p.allowed(sub.Endpoint) || sub.Keys.Auth == "" || sub.Keys.P256dh == "" {
		return errors.New("unknown push service")
	}
	b, _ := json.Marshal(sub)
	_, err := p.b.store.db.Exec(`INSERT INTO push (endpoint, user_id, device, sub, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (endpoint) DO UPDATE SET user_id = excluded.user_id, device = excluded.device, sub = excluded.sub, error = ''`, sub.Endpoint, user, device, string(b), now())
	return err
}

func (p *Push) unsubscribe(user UserID, endpoint string) error {
	_, err := p.b.store.db.Exec(`DELETE FROM push WHERE user_id = ? AND endpoint = ?`, user, endpoint)
	return err
}

type pushStatus struct {
	Endpoint string `json:"endpoint"`
	OK       int64  `json:"ok"`
	Error    string `json:"error"`
	sub      webpush.Subscription
}

func (p *Push) list(user UserID) (out []pushStatus) {
	rows, err := p.b.store.db.Query(`SELECT endpoint, ok_at, error, sub FROM push WHERE user_id = ?`, user)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var s pushStatus
		var raw string
		if rows.Scan(&s.Endpoint, &s.OK, &s.Error, &raw) == nil && json.Unmarshal([]byte(raw), &s.sub) == nil {
			out = append(out, s)
		}
	}
	return
}

type pushNote struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Tag      string `json:"tag"`
	Navigate string `json:"navigate"`
}

// payload is a Declarative Web Push message: Safari since iOS 18.4 shows it without running our service
// worker. Otherwise iOS ends a subscription when the worker fails to show something a few times. Other
// browsers hand it to the worker, see sw.js. https://webkit.org/blog/16535/meet-declarative-web-push/
func (p *Push) payload(note pushNote) []byte {
	if note.Title == "" {
		note.Title = "Signal" // without a title Safari drops it
	}
	note.Navigate = p.b.cfg.BaseURL.JoinPath("/").String()
	b, _ := json.Marshal(map[string]any{"web_push": 8030, "notification": note})
	return b
}

// How long the watch gets to show a message itself before the phone notification goes out.
const watchHeadStart = 6 * time.Second

// deliver sends one message to the user's browsers, unless the watch is showing it already.
func (p *Push) deliver(user UserID, in *Incoming) {
	if (p.b.hub.pluginActive(user) || p.b.hub.isOnline(user, "watch")) && p.b.hub.waitShown(user, in.Seq, watchHeadStart) {
		return
	}
	note := pushNote{Title: in.Sender, Body: shorten(in.Text, 500), Tag: fmt.Sprintf("chat-%d", in.Chat)}
	if !in.DM && in.ChatName != in.Sender {
		note.Title = in.Sender + " · " + in.ChatName
	}
	p.send(user, note)
}

func (p *Push) signInAgain(user UserID) {
	note := pushNote{Title: "Signal Pebble", Body: "Please link Signal again to keep getting messages.", Tag: "sign-in"}
	if p.b.store.settings(user).Lang == "de" {
		note.Body = "Bitte verknüpfe Signal neu, um weiter Nachrichten zu bekommen."
	}
	p.send(user, note)
}

// send returns how many browsers accepted the notification.
func (p *Push) send(user UserID, note pushNote) (sent int) {
	payload := p.payload(note)
	for _, s := range p.list(user) {
		err := p.sendOne(&s.sub, payload)
		if errors.Is(err, errPushGone) {
			_ = p.unsubscribe(user, s.Endpoint)
			p.b.log.Info().Str("user", string(user)).Msg("Removed an expired push subscription")
		} else if err != nil {
			p.b.log.Warn().Err(err).Str("user", string(user)).Msg("Push failed")
			_, _ = p.b.store.db.Exec(`UPDATE push SET error = ? WHERE endpoint = ?`, err.Error(), s.Endpoint)
		} else {
			sent++
			_, _ = p.b.store.db.Exec(`UPDATE push SET error = '', ok_at = ? WHERE endpoint = ?`, now(), s.Endpoint)
		}
	}
	return
}

var errPushGone = errors.New("push subscription expired")

func (p *Push) sendOne(sub *webpush.Subscription, payload []byte) (err error) {
	subscriber := p.b.cfg.BaseURL.String() // Apple insists on an https: or mailto: contact
	if p.b.cfg.BaseURL.Scheme != "https" {
		subscriber = "https://example.org"
	}
	for _, wait := range []time.Duration{0, 2 * time.Second, 10 * time.Second, 30 * time.Second} {
		time.Sleep(wait)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		var resp *http.Response
		resp, err = webpush.SendNotificationWithContext(ctx, payload, sub, &webpush.Options{
			HTTPClient: p.client, Subscriber: subscriber, TTL: 12 * 3600, Urgency: webpush.UrgencyHigh,
			VAPIDPublicKey: p.public, VAPIDPrivateKey: p.secret,
		})
		cancel()
		if err != nil {
			err = errors.New("push service not reachable")
			continue
		}
		_ = resp.Body.Close()
		switch {
		case resp.StatusCode < 300:
			return nil
		case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
			return errPushGone
		case resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500:
			return fmt.Errorf("push service answered %d", resp.StatusCode)
		}
		err = fmt.Errorf("push service answered %d", resp.StatusCode)
	}
	return
}
