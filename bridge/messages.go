package main

import (
	"errors"
	"slices"
	"strings"
)

// Incoming is a message somebody should be told about.
type Incoming struct {
	Seq       int64    `json:"seq"`
	Chat      int64    `json:"chat"`
	ChatName  string   `json:"chat_name"`
	DM        bool     `json:"dm"`
	Sender    string   `json:"sender"`
	Text      string   `json:"text"`
	Msg       int64    `json:"msg"`
	At        int64    `json:"at"`
	Catchup   bool     `json:"catchup,omitempty"`
	Quiet     bool     `json:"quiet,omitempty"` // shown some other way already, the plugin stays silent
	Popup     bool     `json:"popup"`
	Quick     []string `json:"quick"`
	Reactions []string `json:"reactions"`
}

type Chat struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	DM      bool   `json:"dm"`
	Fav     bool   `json:"fav"`
	Unread  int    `json:"unread"`
	At      int64  `json:"at"`
	Preview string `json:"preview"`
}

type Message struct {
	ID        int64    `json:"id"`
	Own       bool     `json:"own"`
	Unread    bool     `json:"unread,omitempty"`
	Sender    string   `json:"sender"`
	Text      string   `json:"text"`
	Rich      string   `json:"rich,omitempty"` // the same with its formatting, or the caption of a picture, see rich.go
	At        int64    `json:"at"`
	Reactions string   `json:"reactions,omitempty"`
	Picture   *Picture `json:"picture,omitempty"`
	Reply     bool     `json:"reply,omitempty"` // to another message, see original
}

var words = map[string]map[string]string{
	"en": {"photo": "Photo", "video": "Video", "voice": "Voice message", "audio": "Audio", "file": "File", "sticker": "Sticker",
		"contact": "Contact", "poll": "Poll", "once": "View-once message, see your phone", "message": "New message", "you": "You",
		"unnamed": "Unnamed group", "group": "Group", "person": "Person", "self": "Note to Self"},
	"de": {"photo": "Foto", "video": "Video", "voice": "Sprachnachricht", "audio": "Audio", "file": "Datei", "sticker": "Sticker",
		"contact": "Kontakt", "poll": "Umfrage", "once": "Einmal-Nachricht, siehe Handy", "message": "Neue Nachricht", "you": "Du",
		"unnamed": "Gruppe ohne Namen", "group": "Gruppe", "person": "Person", "self": "Notiz an mich"},
}

func word(lang, key string) string {
	if w, ok := words[lang]; ok {
		return w[key]
	}
	return words["en"][key]
}

// describe turns a message into text for a small screen.
func describe(e *Entry, lang string) string {
	if e.Kind == kindText {
		return e.Text
	}
	label := word(lang, e.Kind)
	if e.Label != "" {
		if e.Kind == kindPhoto {
			label += " (" + e.Label + ")"
		} else {
			label += " " + e.Label
		}
	}
	if e.Text != "" {
		label += ": " + e.Text
	}
	return label
}

func (a *Account) name(info *ChatInfo) string {
	lang := a.b.store.settings(a.User).Lang
	if who, ok := info.ID.person(); ok {
		if who == string(a.User) {
			return word(lang, "self")
		}
		return a.chats.personName(who)
	}
	if info.Name == "" {
		return word(lang, "unnamed")
	}
	return info.Name
}

func isDM(chat ChatID) bool { _, ok := chat.person(); return ok }

func (a *Account) incoming(rec Alert) (*Incoming, error) {
	e, err := a.chats.entry(rec.Event)
	if err != nil {
		return nil, err
	}
	info, err := a.chats.info(e.Chat)
	if err != nil {
		return nil, err
	}
	s := a.b.store.settings(a.User)
	return &Incoming{
		Seq: rec.Seq, Chat: rec.Chat, ChatName: a.name(info), DM: isDM(e.Chat), Sender: a.chats.personName(e.Sender),
		Text: shorten(describe(e, s.Lang), 1000), Msg: e.ID, At: e.At, Catchup: rec.Catchup,
		Popup: s.Popups, Quick: s.Quick, Reactions: s.Reactions,
	}, nil
}

var errNotFound = errors.New("not found")

func shorten(s string, runes int) string {
	r := []rune(s)
	if len(r) <= runes {
		return s
	}
	return strings.TrimRight(string(r[:runes-1]), " ") + "…"
}

const maxFavourites = 10

// chatList lists the most recent chats, newest first. Favourites come before them, unless somebody prefers
// to have them in between. Archived and blocked chats are left out, and those hidden on the web page.
func (a *Account) chatList(limit int) ([]Chat, error) {
	infos, err := a.chats.recent()
	if err != nil {
		return nil, err
	}
	s := a.b.store.settings(a.User)
	favourites, recent := []Chat{}, []Chat{}
	for _, i := range infos {
		first := i.first() && s.Favourites && len(favourites) < maxFavourites
		if !first && len(recent) == limit || i.off() {
			continue
		}
		c, err := a.chat(i, s.Lang)
		if err != nil {
			return nil, err
		}
		if c.Fav = first; first {
			favourites = append(favourites, *c)
		} else {
			recent = append(recent, *c)
		}
	}
	return append(favourites, recent...), nil
}

func (a *Account) chat(i *ChatInfo, lang string) (*Chat, error) {
	handle, err := a.b.store.chatHandle(a.User, i.ID)
	if err != nil {
		return nil, err
	}
	c := &Chat{ID: handle, Name: a.name(i), DM: isDM(i.ID), Unread: i.Unread}
	last, err := a.chats.last(i.ID, 1)
	if err != nil || len(last) == 0 {
		return c, err
	}
	c.At, c.Preview = last[0].Came, shorten(describe(last[0], lang), 100)
	if last[0].Sender == string(a.User) {
		c.Preview = word(lang, "you") + ": " + c.Preview
	} else if !c.DM {
		c.Preview = a.chats.personName(last[0].Sender) + ": " + c.Preview
	}
	return c, nil
}

// messages returns the newest messages of a chat, oldest first.
func (a *Account) messages(chat ChatID, limit int) ([]Message, error) {
	found, err := a.chats.last(chat, limit)
	if err != nil {
		return nil, err
	}
	lang := a.b.store.settings(a.User).Lang
	out := make([]Message, 0, len(found))
	for _, e := range slices.Backward(found) {
		out = append(out, *a.readable(e, lang))
	}
	return out, nil
}

func (a *Account) readable(e *Entry, lang string) *Message {
	return &Message{ID: e.ID, Own: e.Sender == string(a.User), Unread: !e.Read, Sender: a.chats.personName(e.Sender),
		Text: shorten(describe(e, lang), 1000), Rich: shorten(e.Rich, 1000), At: e.At, Reactions: a.chats.reactions(e.ID),
		Picture: pictureOf(e), Reply: e.QuoteAt != 0}
}

// original returns the message that another one replies to. If it is not here, the quote says what it was.
func (a *Account) original(chat ChatID, msg int64) (*Message, error) {
	e, err := a.chats.entry(msg)
	if err != nil {
		return nil, err
	} else if e.Chat != chat || e.QuoteAt == 0 {
		return nil, errNotFound
	}
	lang := a.b.store.settings(a.User).Lang
	first, err := a.chats.named(chat, e.QuoteAuthor, e.QuoteAt)
	if err == nil {
		return a.readable(first, lang), nil
	} else if !errors.Is(err, errNotFound) || e.QuoteText == "" {
		return nil, err
	}
	return &Message{Own: e.QuoteAuthor == string(a.User), Sender: a.chats.personName(e.QuoteAuthor), Text: e.QuoteText, At: e.QuoteAt}, nil
}

// unread counts chats with unread messages, without the ignored ones.
func (a *Account) unread() (n int) {
	infos, _ := a.chats.recent()
	for _, i := range infos {
		if i.Unread > 0 && !i.off() && !i.quiet() {
			n++
		}
	}
	return
}
