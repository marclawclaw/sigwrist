package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Store holds what the bridge itself needs: users, linked devices, push subscriptions and the
// queue of notifications. Chats and messages are in one database per user, see chats.go.
type Store struct {
	db  *sql.DB
	key []byte
}

const schema = `
CREATE TABLE IF NOT EXISTS kv (key TEXT PRIMARY KEY, value BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS user (
	id TEXT PRIMARY KEY, active INTEGER NOT NULL, settings TEXT NOT NULL, alive_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS device (
	id INTEGER PRIMARY KEY AUTOINCREMENT, user_id TEXT NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL,
	token_hash TEXT NOT NULL UNIQUE, created_at INTEGER NOT NULL, seen_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS chat (
	handle INTEGER PRIMARY KEY AUTOINCREMENT, user_id TEXT NOT NULL, room_id TEXT NOT NULL, UNIQUE (user_id, room_id)
);
CREATE TABLE IF NOT EXISTS push (
	endpoint TEXT PRIMARY KEY, user_id TEXT NOT NULL, device INTEGER NOT NULL, sub TEXT NOT NULL, created_at INTEGER NOT NULL,
	ok_at INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS alert (
	seq INTEGER PRIMARY KEY AUTOINCREMENT, user_id TEXT NOT NULL, chat INTEGER NOT NULL, event INTEGER NOT NULL,
	at INTEGER NOT NULL, catchup INTEGER NOT NULL, UNIQUE (user_id, event)
);
CREATE TABLE IF NOT EXISTS op (
	user_id TEXT NOT NULL, op_id TEXT NOT NULL, txn_id TEXT NOT NULL, at INTEGER NOT NULL, PRIMARY KEY (user_id, op_id)
);`

func openStore(dir string, key []byte) (*Store, error) {
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(dir, "bridge.db")+"?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate&_secure_delete=1")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		return nil, err
	}
	return &Store{db: db, key: key}, nil
}

func now() int64 { return time.Now().UnixMilli() }

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// derive makes an independent key from the master key.
func (s *Store) derive(purpose string) []byte {
	// The first name of this app. It has to stay: with another text, nothing stored before can be read any more
	k, err := hkdf.Key(sha256.New, s.key, nil, "signal-pebble/"+purpose, 32)
	if err != nil {
		panic(err)
	}
	return k
}

// secret returns a stored secret, encrypted with the master key; create makes it the first time.
func (s *Store) secret(name string, create func() ([]byte, error)) ([]byte, error) {
	block, err := aes.NewCipher(s.derive("secrets"))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	var sealed []byte
	err = s.db.QueryRow(`SELECT value FROM kv WHERE key = ?`, name).Scan(&sealed)
	if err == nil {
		if len(sealed) < gcm.NonceSize() {
			return nil, errors.New("stored secret is damaged")
		}
		plain, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], []byte(name))
		if err != nil {
			return nil, errors.New("cannot decrypt stored secrets: is MASTER_KEY the one this data was created with?")
		}
		return plain, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	plain, err := create()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	_, err = s.db.Exec(`INSERT INTO kv (key, value) VALUES (?, ?)`, name, gcm.Seal(nonce, nonce, plain, []byte(name)))
	return plain, err
}

func (s *Store) getKV(key string) string {
	var v string
	_ = s.db.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	return v
}

func (s *Store) setKV(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Settings are the choices a person makes on the web page.
type Settings struct {
	Lang   string `json:"lang"`
	Popups bool   `json:"popups"`
	// Favourite chats above the recent ones
	Favourites bool `json:"favourites"`
	// What groups notify about: groupsAll, groupsPause or groupsMentions
	Groups string `json:"groups"`
	// Favourite groups notify about everything, like direct chats
	FavouriteAlerts bool     `json:"favourite_alerts"`
	Quick           []string `json:"quick"`
	Reactions       []string `json:"reactions"`
}

const (
	groupsAll      = "all"
	groupsPause    = "pause" // after a notification the group is quiet for groupPause, or until it is read
	groupsMentions = "mentions"
)

func defaultSettings(lang string) Settings {
	s := Settings{Lang: "en", Popups: true, Favourites: true, Groups: groupsPause, FavouriteAlerts: true, Reactions: []string{"👍", "❤️", "😂", "😮", "😢", "🙏"},
		Quick: []string{"OK", "Yes", "No", "On my way", "Thanks!", "Call you later"}}
	if lang == "de" {
		s.Lang = "de"
		s.Quick = []string{"OK", "Ja", "Nein", "Bin unterwegs", "Danke!", "Ich melde mich später"}
	}
	return s
}

func (s *Store) activeUsers() (users []UserID, err error) {
	rows, err := s.db.Query(`SELECT id FROM user WHERE active = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u UserID
		if err = rows.Scan(&u); err != nil {
			return
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func (s *Store) activateUser(user UserID, lang string) error {
	b, _ := json.Marshal(defaultSettings(lang))
	_, err := s.db.Exec(`INSERT INTO user (id, active, settings, alive_at) VALUES (?, 1, ?, ?)
		ON CONFLICT (id) DO UPDATE SET active = 1, alive_at = excluded.alive_at`, user, string(b), now())
	return err
}

func (s *Store) deactivateUser(user UserID) error {
	_, err := s.db.Exec(`UPDATE user SET active = 0 WHERE id = ?`, user)
	if err == nil {
		// The per-user database is gone, so its row numbers mean nothing any more.
		_, err = s.db.Exec(`DELETE FROM alert WHERE user_id = ?`, user)
	}
	return err
}

func (s *Store) settings(user UserID) Settings {
	var raw string
	out := defaultSettings("en")
	if s.db.QueryRow(`SELECT settings FROM user WHERE id = ?`, user).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

func (s *Store) saveSettings(user UserID, v Settings) error {
	b, _ := json.Marshal(v)
	_, err := s.db.Exec(`UPDATE user SET settings = ? WHERE id = ?`, string(b), user)
	return err
}

func (s *Store) aliveAt(user UserID) (at int64) {
	_ = s.db.QueryRow(`SELECT alive_at FROM user WHERE id = ?`, user).Scan(&at)
	return
}

func (s *Store) setAlive(user UserID, at int64) {
	_, _ = s.db.Exec(`UPDATE user SET alive_at = ? WHERE id = ?`, at, user)
}

// Device is something that holds a bridge token: a watch, an Android phone or a web session.
type Device struct {
	ID      int64  `json:"id"`
	User    UserID `json:"-"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Created int64  `json:"created"`
	Seen    int64  `json:"seen"`
}

const webSessionLife = 90 * 24 * time.Hour

func (s *Store) addDevice(user UserID, kind, name string) (string, error) {
	token := randomToken()
	_, err := s.db.Exec(`INSERT INTO device (user_id, kind, name, token_hash, created_at, seen_at) VALUES (?, ?, ?, ?, ?, ?)`,
		user, kind, name, hashToken(token), now(), now())
	return token, err
}

func (s *Store) deviceByToken(token string) *Device {
	if token == "" {
		return nil
	}
	d := &Device{}
	err := s.db.QueryRow(`SELECT id, user_id, kind, name, created_at, seen_at FROM device WHERE token_hash = ?`, hashToken(token)).
		Scan(&d.ID, &d.User, &d.Kind, &d.Name, &d.Created, &d.Seen)
	if err != nil || (d.Kind == "web" && now()-d.Seen > webSessionLife.Milliseconds()) {
		return nil
	}
	if now()-d.Seen > 60_000 {
		_, _ = s.db.Exec(`UPDATE device SET seen_at = ? WHERE id = ?`, now(), d.ID)
	}
	return d
}

func (s *Store) devices(user UserID) ([]Device, error) {
	rows, err := s.db.Query(`SELECT id, user_id, kind, name, created_at, seen_at FROM device WHERE user_id = ? AND kind <> 'web' ORDER BY id`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		if err = rows.Scan(&d.ID, &d.User, &d.Kind, &d.Name, &d.Created, &d.Seen); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) otherSessions(user UserID, but int64) (n int) {
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM device WHERE user_id = ? AND kind = 'web' AND id <> ? AND seen_at > ?`,
		user, but, now()-webSessionLife.Milliseconds()).Scan(&n)
	return
}

func (s *Store) endOtherSessions(user UserID, but int64) error {
	_, err := s.db.Exec(`DELETE FROM device WHERE user_id = ? AND kind = 'web' AND id <> ?`, user, but)
	s.prunePush()
	return err
}

// prunePush ends the notifications of browsers that are signed out.
func (s *Store) prunePush() {
	_, _ = s.db.Exec(`DELETE FROM push WHERE device NOT IN (SELECT id FROM device)`)
}

// flushDeleted empties SQLite's log of changes, which otherwise keeps what was deleted from the database itself.
func flushDeleted(db *sql.DB) error {
	var busy, pages, moved int
	return db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &pages, &moved)
}

// openedBy is the name of a web session that a watch opened.
func openedBy(watch int64) string { return fmt.Sprint("watch ", watch) }

func (s *Store) removeDevice(user UserID, device int64) error {
	// With a watch go the web sessions opened from its settings
	_, err := s.db.Exec(`DELETE FROM device WHERE user_id = ? AND (id = ? OR kind = 'web' AND name = ?)`, user, device, openedBy(device))
	s.prunePush()
	return err
}

// chatHandle gives a chat a small number, because chat IDs are too long for the watch.
func (s *Store) chatHandle(user UserID, room ChatID) (h int64, err error) {
	err = s.db.QueryRow(`SELECT handle FROM chat WHERE user_id = ? AND room_id = ?`, user, room).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRow(`INSERT INTO chat (user_id, room_id) VALUES (?, ?)
			ON CONFLICT (user_id, room_id) DO UPDATE SET room_id = room_id RETURNING handle`, user, room).Scan(&h)
	}
	return
}

func (s *Store) chatRoom(user UserID, handle int64) (room ChatID, err error) {
	err = s.db.QueryRow(`SELECT room_id FROM chat WHERE user_id = ? AND handle = ?`, user, handle).Scan(&room)
	return
}

// Alert points at a message somebody should be told about. The text stays in the user's database.
type Alert struct {
	Seq, Chat, Event, At int64
	Catchup              bool
}

// addAlert returns false if this message already had its alert.
func (s *Store) addAlert(user UserID, a *Alert) (bool, error) {
	err := s.db.QueryRow(`INSERT INTO alert (user_id, chat, event, at, catchup) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING RETURNING seq`, user, a.Chat, a.Event, a.At, a.Catchup).Scan(&a.Seq)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) alertsAfter(user UserID, seq int64, limit int) (out []Alert, err error) {
	rows, err := s.db.Query(`SELECT seq, chat, event, at, catchup FROM (
		SELECT * FROM alert WHERE user_id = ? AND seq > ? ORDER BY seq DESC LIMIT ?) ORDER BY seq`, user, seq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Alert
		if err = rows.Scan(&a.Seq, &a.Chat, &a.Event, &a.At, &a.Catchup); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// lastAlert returns the newest alert of a chat, or nil.
func (s *Store) lastAlert(user UserID, chat int64) (*Alert, error) {
	a := &Alert{Chat: chat}
	err := s.db.QueryRow(`SELECT seq, event, at, catchup FROM alert WHERE user_id = ? AND chat = ? ORDER BY seq DESC LIMIT 1`, user, chat).
		Scan(&a.Seq, &a.Event, &a.At, &a.Catchup)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

func (s *Store) lastSeq(user UserID) (seq int64) {
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM alert WHERE user_id = ?`, user).Scan(&seq)
	return
}

func (s *Store) opTxn(user UserID, op string) (txn string) {
	_ = s.db.QueryRow(`SELECT txn_id FROM op WHERE user_id = ? AND op_id = ?`, user, op).Scan(&txn)
	return
}

func (s *Store) saveOp(user UserID, op, txn string) error {
	_, err := s.db.Exec(`INSERT INTO op (user_id, op_id, txn_id, at) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, op_id) DO UPDATE SET txn_id = excluded.txn_id`, user, op, txn, now())
	return err
}

// cleanup forgets old alerts, operation IDs and web sessions.
func (s *Store) cleanup(ctx context.Context) {
	for {
		day := now() - 24*time.Hour.Milliseconds()
		_, _ = s.db.Exec(`DELETE FROM alert WHERE at < ?`, day)
		_, _ = s.db.Exec(`DELETE FROM op WHERE at < ?`, day)
		_, _ = s.db.Exec(`DELETE FROM device WHERE kind = 'web' AND seen_at < ?`, now()-webSessionLife.Milliseconds())
		s.prunePush()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}
