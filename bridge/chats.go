package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Chats is one person's chats. signal-cli keeps no messages, so they are stored here.
type Chats struct {
	db    *sql.DB
	phone func() map[ChatID]phoneChat // how they are in Signal
}

const chatSchema = `
CREATE TABLE IF NOT EXISTS chat (
	id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', favourite INTEGER NOT NULL DEFAULT 0, muted INTEGER NOT NULL DEFAULT 0,
	hidden INTEGER NOT NULL DEFAULT 0, expires INTEGER NOT NULL DEFAULT 0, normal INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS person (id TEXT PRIMARY KEY, number TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS person_number ON person (number);
CREATE TABLE IF NOT EXISTS message (
	id INTEGER PRIMARY KEY AUTOINCREMENT, chat TEXT NOT NULL, sender TEXT NOT NULL, at INTEGER NOT NULL, kind TEXT NOT NULL,
	text TEXT NOT NULL, rich TEXT NOT NULL, file TEXT NOT NULL, width INTEGER NOT NULL, height INTEGER NOT NULL, label TEXT NOT NULL,
	quote_at INTEGER NOT NULL, quote_author TEXT NOT NULL, quote_text TEXT NOT NULL,
	mention INTEGER NOT NULL, read INTEGER NOT NULL, expires INTEGER NOT NULL, gone_at INTEGER NOT NULL,
	came INTEGER NOT NULL, UNIQUE (chat, sender, at)
);
CREATE INDEX IF NOT EXISTS message_order ON message (chat, came);
CREATE INDEX IF NOT EXISTS message_gone ON message (gone_at) WHERE gone_at > 0;
CREATE TABLE IF NOT EXISTS revision (
	chat TEXT NOT NULL, sender TEXT NOT NULL, at INTEGER NOT NULL, message INTEGER NOT NULL REFERENCES message ON DELETE CASCADE,
	PRIMARY KEY (chat, sender, at)
);
CREATE TABLE IF NOT EXISTS reaction (
	message INTEGER NOT NULL REFERENCES message ON DELETE CASCADE, who TEXT NOT NULL, emoji TEXT NOT NULL, PRIMARY KEY (message, who)
);`

func openChats(path string) (*Chats, error) {
	// secure_delete overwrites what is deleted, for messages that disappear
	db, err := sql.Open("sqlite3", "file:"+path+"?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate&_foreign_keys=1&_secure_delete=1")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(chatSchema); err != nil {
		_ = db.Close()
		return nil, err
	}
	// Bridges before 0.1.1 have no such column
	var n int
	if err = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('chat') WHERE name = 'normal'`).Scan(&n); err == nil && n == 0 {
		_, err = db.Exec(`ALTER TABLE chat ADD COLUMN normal INTEGER NOT NULL DEFAULT 0`)
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Chats{db: db, phone: func() map[ChatID]phoneChat { return nil }}, nil
}

// What a message is, apart from text
const (
	kindText    = "text"
	kindPhoto   = "photo"
	kindVideo   = "video"
	kindVoice   = "voice"
	kindAudio   = "audio"
	kindFile    = "file"
	kindSticker = "sticker"
	kindContact = "contact"
	kindPoll    = "poll"
	kindOnce    = "once" // to be seen once, so only on the phone
)

// Entry is a stored message.
type Entry struct {
	ID            int64
	Chat          ChatID
	Sender        string
	At            int64 // when it was sent. With the sender, this is how Signal names a message.
	Kind          string
	Text, Rich    string
	File          string // of a picture, in signal-cli's folder of attachments
	Width, Height int
	Label         string // name of a file, or how many pictures
	QuoteAt       int64
	QuoteAuthor   string
	QuoteText     string
	Mention, Read bool
	Expires       int64 // seconds, 0 for never
	GoneAt        int64 // when it disappears, 0 while that is not known
	Reply         bool  // Mention is only for a reply to the person. Not stored.
	Came          int64 // for sorting: At, but never later than when it came in, whatever the sender's clock says
}

const entryColumns = `id, chat, sender, at, kind, text, rich, file, width, height, label, quote_at, quote_author, quote_text, mention, read, expires, gone_at, came`

func scanEntry(row interface{ Scan(...any) error }) (*Entry, error) {
	e := &Entry{}
	err := row.Scan(&e.ID, &e.Chat, &e.Sender, &e.At, &e.Kind, &e.Text, &e.Rich, &e.File, &e.Width, &e.Height, &e.Label,
		&e.QuoteAt, &e.QuoteAuthor, &e.QuoteText, &e.Mention, &e.Read, &e.Expires, &e.GoneAt, &e.Came)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return e, err
}

func (c *Chats) entries(query string, args ...any) (out []*Entry, err error) {
	rows, err := c.db.Query(`SELECT `+entryColumns+` FROM message `+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (c *Chats) entry(id int64) (*Entry, error) {
	return scanEntry(c.db.QueryRow(`SELECT `+entryColumns+` FROM message WHERE id = ?`, id))
}

// add stores a message. It returns false if it is there already, as Signal sometimes delivers twice.
func (c *Chats) add(e *Entry) (bool, error) {
	if _, err := c.db.Exec(`INSERT INTO chat (id) VALUES (?) ON CONFLICT DO NOTHING`, e.Chat); err != nil {
		return false, err
	}
	e.Came = min(e.At, now())
	err := c.db.QueryRow(`INSERT INTO message (chat, sender, at, kind, text, rich, file, width, height, label, quote_at, quote_author,
		quote_text, mention, read, expires, gone_at, came) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING RETURNING id`,
		e.Chat, e.Sender, e.At, e.Kind, e.Text, e.Rich, e.File, e.Width, e.Height, e.Label, e.QuoteAt, e.QuoteAuthor,
		e.QuoteText, e.Mention, e.Read, e.Expires, e.GoneAt, e.Came).Scan(&e.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// named finds a message the way Signal names it, also by the time of a later version.
func (c *Chats) named(chat ChatID, sender string, at int64) (*Entry, error) {
	return scanEntry(c.db.QueryRow(`SELECT `+entryColumns+` FROM message WHERE id = COALESCE(
		(SELECT id FROM message WHERE chat = ?1 AND sender = ?2 AND at = ?3),
		(SELECT message FROM revision WHERE chat = ?1 AND sender = ?2 AND at = ?3))`, chat, sender, at))
}

func (c *Chats) edit(e *Entry, at int64, text, rich string) error {
	if _, err := c.db.Exec(`UPDATE message SET text = ?, rich = ? WHERE id = ?`, text, rich, e.ID); err != nil {
		return err
	}
	_, err := c.db.Exec(`INSERT INTO revision (chat, sender, at, message) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`, e.Chat, e.Sender, at, e.ID)
	return err
}

func (c *Chats) remove(id int64) error {
	_, err := c.db.Exec(`DELETE FROM message WHERE id = ?`, id)
	return err
}

// react stores somebody's reaction in place of their last one. Without an emoji it is taken back.
func (c *Chats) react(message int64, who, emoji string) (err error) {
	if emoji == "" {
		_, err = c.db.Exec(`DELETE FROM reaction WHERE message = ? AND who = ?`, message, who)
	} else {
		_, err = c.db.Exec(`INSERT INTO reaction (message, who, emoji) VALUES (?, ?, ?) ON CONFLICT DO UPDATE SET emoji = excluded.emoji`, message, who, emoji)
	}
	return
}

func (c *Chats) reactions(message int64) string {
	var all string
	_ = c.db.QueryRow(`SELECT COALESCE(GROUP_CONCAT(emoji, ''), '') FROM (SELECT DISTINCT emoji FROM reaction WHERE message = ? ORDER BY emoji)`, message).Scan(&all)
	return all
}

// unreadUpTo lists what others wrote in a chat that has not been read, up to a time.
func (c *Chats) unreadUpTo(chat ChatID, came int64) ([]*Entry, error) {
	return c.entries(`WHERE chat = ? AND read = 0 AND came <= ? ORDER BY came`, chat, came)
}

// setRead also starts the clock of messages that disappear.
func (c *Chats) setRead(chat ChatID, sender string, came int64) (changed bool, err error) {
	res, err := c.db.Exec(`UPDATE message SET read = 1, gone_at = CASE WHEN expires > 0 AND gone_at = 0 THEN ? + expires * 1000 ELSE gone_at END
		WHERE chat = ? AND came <= ? AND read = 0 AND (sender = ? OR ? = '')`, now(), chat, came, sender, sender)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// due lists messages whose time is up, and those from before a time.
func (c *Chats) due(before int64) ([]*Entry, error) {
	return c.entries(`WHERE gone_at > 0 AND gone_at <= ? OR came < ?`, now(), before)
}

// ChatInfo is what is known about a chat apart from its messages.
type ChatInfo struct {
	ID      ChatID
	Name    string
	Choice  string     // what somebody chose on the web page, see asInSignal
	Phone   *phoneChat // how the chat is in Signal, nil if that is not known
	Hidden  bool       // blocked or archived
	Expires int64
	Unread  int
}

// What somebody can choose for a chat on the web page. Everything but asInSignal overrides Signal.
const (
	asInSignal      = ""
	choiceNormal    = "normal"
	choiceFavourite = "favourite"
	choiceMuted     = "muted" // and hidden from the watch
)

// first says whether the chat belongs above the recent ones.
func (i *ChatInfo) first() bool {
	return i.Choice == choiceFavourite || i.Choice == asInSignal && i.Phone != nil && i.Phone.Pinned
}

// off says whether the chat is not for the watch at all.
func (i *ChatInfo) off() bool { return i.Choice == choiceMuted || i.Hidden }

// quiet says whether the chat is muted in Signal, and that counts.
func (i *ChatInfo) quiet() bool {
	return i.Choice == asInSignal && i.Phone != nil && i.Phone.muted()
}

const infoQuery = `SELECT c.id, COALESCE(NULLIF(c.name, ''), p.name, ''), c.favourite, c.muted, c.normal, c.hidden, c.expires,
	(SELECT COUNT(*) FROM message m WHERE m.chat = c.id AND m.read = 0) FROM chat c LEFT JOIN person p ON c.id = 'u:' || p.id `

func (c *Chats) infos(query string, args ...any) (out []*ChatInfo, err error) {
	phone := c.phone()
	rows, err := c.db.Query(infoQuery+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		i := &ChatInfo{}
		var favourite, muted, normal bool
		if err = rows.Scan(&i.ID, &i.Name, &favourite, &muted, &normal, &i.Hidden, &i.Expires, &i.Unread); err != nil {
			return nil, err
		}
		switch {
		case muted:
			i.Choice = choiceMuted
		case favourite:
			i.Choice = choiceFavourite
		case normal:
			i.Choice = choiceNormal
		}
		if p, ok := phone[i.ID]; ok {
			i.Phone = &p
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// info also answers for a chat without any messages, such as one with a person found by name.
func (c *Chats) info(chat ChatID) (*ChatInfo, error) {
	found, err := c.infos(`WHERE c.id = ?`, chat)
	if err != nil {
		return nil, err
	} else if len(found) > 0 {
		return found[0], nil
	}
	i := &ChatInfo{ID: chat}
	if p, ok := c.phone()[chat]; ok {
		i.Phone = &p
	}
	if who, ok := chat.person(); ok {
		i.Name = c.personName(who)
	}
	return i, nil
}

// recent lists chats that have messages, the latest first.
func (c *Chats) recent() ([]*ChatInfo, error) {
	return c.infos(`JOIN (SELECT chat, MAX(came) AS last FROM message GROUP BY chat) l ON l.chat = c.id ORDER BY l.last DESC`)
}

func (c *Chats) last(chat ChatID, limit int) ([]*Entry, error) {
	return c.entries(`WHERE chat = ? ORDER BY came DESC, id DESC LIMIT ?`, chat, limit)
}

// choose stores what somebody set on the web page.
func (c *Chats) choose(chat ChatID, choice string) error {
	_, err := c.db.Exec(`INSERT INTO chat (id, favourite, muted, normal) VALUES (?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET favourite = excluded.favourite, muted = excluded.muted, normal = excluded.normal`,
		chat, choice == choiceFavourite, choice == choiceMuted, choice == choiceNormal)
	return err
}

func (c *Chats) setChat(chat ChatID, name string, hidden bool, expires int64) error {
	_, err := c.db.Exec(`INSERT INTO chat (id, name, hidden, expires) VALUES (?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, hidden = excluded.hidden, expires = excluded.expires`, chat, name, hidden, expires)
	return err
}

func (c *Chats) setExpires(chat ChatID, seconds int64) error {
	_, err := c.db.Exec(`INSERT INTO chat (id, expires) VALUES (?, ?) ON CONFLICT (id) DO UPDATE SET expires = excluded.expires`, chat, seconds)
	return err
}

func (c *Chats) setGroupName(chat ChatID, name string) error {
	_, err := c.db.Exec(`INSERT INTO chat (id, name) VALUES (?, ?) ON CONFLICT (id) DO UPDATE SET name = excluded.name`, chat, name)
	return err
}

// meet stores somebody's number and name. What is empty leaves the known as it is.
func (c *Chats) meet(id, number, name string) error {
	_, err := c.db.Exec(`INSERT INTO person (id, number, name) VALUES (?, ?, ?) ON CONFLICT (id) DO UPDATE SET
		number = COALESCE(NULLIF(excluded.number, ''), number), name = COALESCE(NULLIF(excluded.name, ''), name)`, id, number, strings.TrimSpace(name))
	return err
}

// whoIs picks one name for a person, as Signal sometimes says the number, sometimes the account ID, and often both.
func (c *Chats) whoIs(uuid, number string) string {
	if uuid != "" {
		return uuid
	}
	var id string
	if c.db.QueryRow(`SELECT id FROM person WHERE number = ? AND number <> '' ORDER BY id = number LIMIT 1`, number).Scan(&id) == nil {
		return id
	}
	return number
}

func (c *Chats) personName(id string) string {
	var name, number string
	_ = c.db.QueryRow(`SELECT name, number FROM person WHERE id = ?`, id).Scan(&name, &number)
	if name != "" {
		return name
	} else if number != "" {
		return number
	} else if strings.HasPrefix(id, "+") {
		return id
	}
	return "?"
}

type person struct{ ID, Number, Name string }

func (c *Chats) people() (out []person, err error) {
	rows, err := c.db.Query(`SELECT id, number, name FROM person WHERE name <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p person
		if err = rows.Scan(&p.ID, &p.Number, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (e *Entry) String() string { return fmt.Sprintf("%s %s@%d", e.Chat, e.Sender, e.At) } // never the text, for logs

func (c *Chats) exists(chat ChatID) (yes bool) {
	_ = c.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM chat WHERE id = ?)`, chat).Scan(&yes)
	return
}

func (c *Chats) needs(file string) (yes bool) {
	_ = c.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM message WHERE file = ?)`, file).Scan(&yes)
	return
}

// files lists the pictures that messages still need, the latest first.
func (c *Chats) files() (out []string, err error) {
	rows, err := c.db.Query(`SELECT file FROM message WHERE file <> '' ORDER BY came DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f string
		if err = rows.Scan(&f); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
