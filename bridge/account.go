package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
)

// Account is one linked Signal account with its chats.
type Account struct {
	sendMu sync.Mutex
	sends  map[string]*sending // by operation ID

	User   UserID
	number string // empty for an account without one
	b      *Bridge
	chats  *Chats
	log    zerolog.Logger

	ctx       context.Context // ends with the account
	end       context.CancelFunc
	refreshed chan struct{} // asks for names and groups

	timeMu   sync.Mutex
	lastTime int64

	alerting sync.Mutex   // one alert at a time, as each decides whether the next one is due
	hushedAt atomic.Int64 // when a message last came in without a notification, see hushed

	phoneMu     sync.Mutex // for what phone read last
	phoneChats  map[ChatID]phoneChat
	phoneRead   time.Time
	phoneFailed bool
}

func (b *Bridge) dbPath(user UserID) string {
	return filepath.Join(b.cfg.DataDir, "users", hashToken(string(user))+".db")
}

func (b *Bridge) newAccount(user UserID) (*Account, error) {
	chats, err := openChats(b.dbPath(user))
	if err != nil {
		return nil, err
	}
	a := &Account{User: user, number: b.store.getKV("number/" + string(user)), b: b, chats: chats,
		log: b.log.With().Str("user", string(user)).Logger(), refreshed: make(chan struct{}, 1), sends: map[string]*sending{}}
	a.ctx, a.end = context.WithCancel(b.ctx)
	chats.phone = a.phone
	return a, chats.meet(string(user), a.number, "")
}

// begin starts what an account does by itself.
func (a *Account) begin() {
	go a.keepNames()
	go a.forgetOld()
}

func (a *Account) close() {
	a.end()
	_ = a.chats.db.Close()
}

// call runs a command of signal-cli for this account.
func (a *Account) call(ctx context.Context, method string, params map[string]any, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	params["account"] = a.signalName()
	return a.b.signal.call(ctx, method, params, out)
}

func (a *Account) signalName() string {
	if a.number != "" {
		return a.number
	}
	return string(a.User)
}

// --- names and groups ---

type signalContact struct {
	Number, UUID, Username, Name, NickName string
	IsArchived, IsBlocked                  bool
	MessageExpirationTime                  int64
	Profile                                *struct{ GivenName, FamilyName string }
}

func (c *signalContact) displayName() string {
	names := []string{c.NickName, c.Name}
	if c.Profile != nil {
		names = append(names, c.Profile.GivenName+" "+c.Profile.FamilyName)
	}
	for _, n := range append(names, c.Username) {
		if n = strings.TrimSpace(n); n != "" {
			return n
		}
	}
	return ""
}

func (a *Account) refresh() {
	select {
	case a.refreshed <- struct{}{}:
	default:
	}
}

func (a *Account) keepNames() {
	wait := time.Duration(0)
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.refreshed:
		case <-time.After(wait):
		}
		wait = 6 * time.Hour
		if err := a.loadNames(a.ctx); err != nil {
			if a.ctx.Err() == nil && !errors.Is(err, errSignalDown) {
				a.log.Warn().Err(err).Msg("Cannot get contacts and groups")
			}
			wait = 10 * time.Second
		}
	}
}

func (a *Account) loadNames(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var people []signalContact
	if err := a.call(ctx, "listContacts", map[string]any{"allRecipients": true}, &people); err != nil {
		return err
	}
	for _, p := range people {
		id := p.UUID
		if id == "" {
			id = p.Number
		}
		if id == "" {
			continue
		}
		name := p.displayName()
		if id == string(a.User) && name == "" {
			name = p.Number
		}
		if err := a.chats.meet(id, p.Number, name); err != nil {
			return err
		}
		if p.IsArchived || p.IsBlocked || p.MessageExpirationTime > 0 || a.chats.exists(personChat(id)) {
			if err := a.chats.setChat(personChat(id), "", p.IsArchived || p.IsBlocked, p.MessageExpirationTime); err != nil {
				return err
			}
		}
	}
	var groups []struct {
		ID, Name              string
		IsMember, IsBlocked   bool
		MessageExpirationTime int64
	}
	if err := a.call(ctx, "listGroups", nil, &groups); err != nil {
		return err
	}
	for _, g := range groups {
		if err := a.chats.setChat(groupChat(g.ID), g.Name, g.IsBlocked || !g.IsMember, g.MessageExpirationTime); err != nil {
			return err
		}
	}
	return nil
}

// --- what comes in ---

type signalMessage struct {
	Timestamp          int64
	Message            string
	ExpiresInSeconds   int64
	IsExpirationUpdate bool
	ViewOnce           bool
	Reaction           *struct {
		Emoji, TargetAuthorNumber, TargetAuthorUUID string
		TargetSentTimestamp                         int64
		IsRemove                                    bool
	}
	Quote *struct {
		ID                       int64
		AuthorNumber, AuthorUUID string
		Text                     string
		Mentions                 []mention
	}
	Mentions    []mention
	TextStyles  []textStyle
	Attachments []struct {
		ContentType, Filename, ID string
		Width, Height             int
		IsVoiceNote               bool
	}
	Sticker *struct {
		PackID    string
		StickerID int
	}
	RemoteDelete *struct{ TargetTimestamp, Timestamp int64 }
	AdminDelete  *struct {
		TargetAuthorNumber, TargetAuthorUUID string
		TargetTimestamp                      int64
	}
	Contacts   []json.RawMessage
	PollCreate *struct{ Question string }
	GroupInfo  *struct{ GroupID, GroupName, Type string }
	// Not a message in a chat
	StoryContext json.RawMessage
}

type signalEdit struct {
	TargetSentTimestamp int64
	DataMessage         *signalMessage
}

type signalEnvelope struct {
	SourceNumber, SourceUUID, SourceName string
	DataMessage                          *signalMessage
	EditMessage                          *signalEdit
	SyncMessage                          *struct {
		Type        string
		SentMessage *struct {
			signalMessage
			DestinationNumber, DestinationUUID string
			EditMessage                        *signalEdit
		}
		ReadMessages []struct {
			SenderNumber, SenderUUID string
			Timestamp                int64
		}
	}
}

// received handles everything signal-cli reports. Answers of signal-cli wait meanwhile, so it must not call it.
func (a *Account) received(raw json.RawMessage) {
	var e signalEnvelope
	if err := json.Unmarshal(raw, &e); err != nil {
		a.log.Warn().Err(err).Msg("Cannot read an event")
		return
	}
	if err := a.handle(&e); err != nil {
		a.log.Err(err).Msg("Cannot store an event")
	}
}

func (a *Account) handle(e *signalEnvelope) error {
	if s := e.SyncMessage; s != nil {
		if s.Type != "" {
			a.refresh()
		}
		if m := s.SentMessage; m != nil {
			msg := &m.signalMessage
			if m.EditMessage != nil && m.EditMessage.DataMessage != nil {
				msg = m.EditMessage.DataMessage
			}
			chat := a.chatFor(msg, m.DestinationUUID, m.DestinationNumber)
			if chat == "" {
				return nil
			}
			return a.message(chat, string(a.User), msg, m.EditMessage)
		}
		return a.readElsewhere(e)
	}
	msg := e.DataMessage
	if e.EditMessage != nil {
		msg = e.EditMessage.DataMessage
	}
	if msg == nil || e.SourceUUID == "" && e.SourceNumber == "" {
		return nil
	}
	sender := a.chats.whoIs(e.SourceUUID, e.SourceNumber)
	if a.chats.personName(sender) == "?" || strings.HasPrefix(a.chats.personName(sender), "+") {
		if err := a.chats.meet(sender, e.SourceNumber, e.SourceName); err != nil {
			return err
		}
		a.refresh()
	}
	return a.message(a.chatFor(msg, e.SourceUUID, e.SourceNumber), sender, msg, e.EditMessage)
}

func (a *Account) chatFor(m *signalMessage, uuid, number string) ChatID {
	if m.GroupInfo != nil && m.GroupInfo.GroupID != "" {
		return groupChat(m.GroupInfo.GroupID)
	}
	if uuid == "" && number == "" {
		return ""
	}
	return personChat(a.chats.whoIs(uuid, number))
}

// readElsewhere takes over what was read in another app.
func (a *Account) readElsewhere(e *signalEnvelope) error {
	for _, r := range e.SyncMessage.ReadMessages {
		sender := a.chats.whoIs(r.SenderUUID, r.SenderNumber)
		found, err := a.chats.entries(`WHERE sender = ? AND at = ? AND read = 0`, sender, r.Timestamp)
		if err != nil {
			return err
		}
		for _, m := range found {
			if changed, err := a.chats.setRead(m.Chat, sender, m.Came); err != nil {
				return err
			} else if changed {
				a.tell("dismiss", m.Chat)
			}
		}
	}
	return nil
}

// tell lets connected watches and phones know that something about a chat has changed.
func (a *Account) tell(what string, chat ChatID) {
	if handle, err := a.b.store.chatHandle(a.User, chat); err == nil {
		a.b.hub.publish(a.User, Live{Type: what, Chat: handle})
	}
}

// message stores a new message, or does what it says to an earlier one.
func (a *Account) message(chat ChatID, sender string, m *signalMessage, edit *signalEdit) error {
	own := sender == string(a.User)
	if len(m.StoryContext) > 0 && string(m.StoryContext) != "null" {
		return nil
	}
	if g := m.GroupInfo; g != nil {
		if g.GroupName != "" {
			if err := a.chats.setGroupName(chat, g.GroupName); err != nil {
				return err
			}
		}
		if g.Type == "UPDATE" {
			a.refresh()
		}
	}
	name := func(p mention) string { return a.chats.personName(a.chats.whoIs(p.UUID, p.Number)) }
	ignore := func(err error) error { // about a message from before this device was linked
		if errors.Is(err, errNotFound) {
			return nil
		}
		return err
	}
	switch {
	case edit != nil:
		old, err := a.chats.named(chat, sender, edit.TargetSentTimestamp)
		if err != nil {
			return ignore(err)
		}
		text, rich := styled(m.Message, m.TextStyles, m.Mentions, name)
		if err = a.chats.edit(old, m.Timestamp, text, rich); err != nil {
			return err
		}
		a.flushDeleted()
	case m.Reaction != nil:
		r := m.Reaction
		old, err := a.chats.named(chat, a.chats.whoIs(r.TargetAuthorUUID, r.TargetAuthorNumber), r.TargetSentTimestamp)
		if err != nil {
			return ignore(err)
		}
		if r.IsRemove {
			r.Emoji = ""
		}
		if err = a.chats.react(old.ID, sender, r.Emoji); err != nil {
			return err
		}
	case m.RemoteDelete != nil:
		// Only one's own messages: the sender is part of the name
		old, err := a.chats.named(chat, sender, max(m.RemoteDelete.TargetTimestamp, m.RemoteDelete.Timestamp))
		if err != nil {
			return ignore(err)
		}
		if err = a.discard(old); err != nil {
			return err
		}
		a.flushDeleted()
	case m.AdminDelete != nil:
		d := m.AdminDelete
		if _, ok := chat.group(); !ok {
			return nil
		}
		old, err := a.chats.named(chat, a.chats.whoIs(d.TargetAuthorUUID, d.TargetAuthorNumber), d.TargetTimestamp)
		if err != nil {
			return ignore(err)
		}
		if err = a.discard(old); err != nil {
			return err
		}
		a.flushDeleted()
	default:
		if err := a.chats.setExpires(chat, m.ExpiresInSeconds); err != nil {
			return err
		}
		e := a.entryOf(chat, sender, m, name)
		if e == nil {
			return nil
		}
		if own {
			e.Read = true
			if e.Expires > 0 {
				e.GoneAt = e.At + e.Expires*1000
			}
		}
		isNew, err := a.chats.add(e)
		if err != nil || !isNew {
			return err
		}
		if own { // who answers has read what came before
			if changed, err := a.chats.setRead(chat, "", e.Came); err != nil {
				return err
			} else if changed {
				a.tell("dismiss", chat)
			}
		} else {
			go a.alert(e)
		}
	}
	a.tell("chat", chat)
	return nil
}

// entryOf turns a message into what is stored of it, or nil if there is nothing to show.
func (a *Account) entryOf(chat ChatID, sender string, m *signalMessage, name func(mention) string) *Entry {
	e := &Entry{Chat: chat, Sender: sender, At: m.Timestamp, Kind: kindText, Expires: m.ExpiresInSeconds}
	if m.IsExpirationUpdate {
		return nil
	}
	if m.ViewOnce {
		for _, f := range m.Attachments {
			a.b.deleteFile(attachmentPath(f.ID))
		}
		e.Kind = kindOnce
		return e
	}
	e.Text, e.Rich = styled(m.Message, m.TextStyles, m.Mentions, name)
	for _, p := range m.Mentions {
		e.Mention = e.Mention || a.chats.whoIs(p.UUID, p.Number) == string(a.User)
	}
	if q := m.Quote; q != nil {
		e.QuoteAt, e.QuoteAuthor = q.ID, a.chats.whoIs(q.AuthorUUID, q.AuthorNumber)
		e.QuoteText, _ = styled(q.Text, nil, q.Mentions, name)
		e.QuoteText = shorten(e.QuoteText, 1000)
		if !e.Mention && e.QuoteAuthor == string(a.User) {
			e.Mention, e.Reply = true, true
		}
	}
	for i, f := range m.Attachments {
		major, _, _ := strings.Cut(f.ContentType, "/")
		kind := kindFile
		switch {
		case f.IsVoiceNote:
			kind = kindVoice
		case major == "image":
			kind = kindPhoto
		case major == "video":
			kind = kindVideo
		case major == "audio":
			kind = kindAudio
		}
		if i == 0 {
			e.Kind = kind
			if kind == kindFile {
				e.Label = f.Filename
			} else if kind == kindPhoto && canShow(f.ContentType) && a.b.fileSize(attachmentPath(f.ID)) <= maxPictureBytes {
				e.File, e.Width, e.Height = attachmentPath(f.ID), f.Width, f.Height
			}
			if len(m.Attachments) > 1 && kind == kindPhoto {
				e.Label = strconv.Itoa(len(m.Attachments))
			}
		}
		if i > 0 || e.File == "" {
			a.b.deleteFile(attachmentPath(f.ID)) // the watch cannot show it, so there is no reason to keep it
		}
	}
	switch {
	case m.Sticker != nil:
		e.Kind = kindSticker
		e.File = path.Join("stickers", path.Base(m.Sticker.PackID), strconv.Itoa(m.Sticker.StickerID))
	case len(m.Contacts) > 0:
		e.Kind = kindContact
	case m.PollCreate != nil:
		e.Kind, e.Text = kindPoll, strings.TrimSpace(m.PollCreate.Question)
	case len(m.Attachments) == 0 && e.Text == "":
		return nil // such as a call, or a change of the group
	}
	return e
}

func attachmentPath(id string) string {
	if id == "" {
		return ""
	}
	return path.Join("attachments", path.Base(id))
}

// signalFiles opens signal-cli's folder. Nothing outside of it can be reached, whatever a file is called.
func (b *Bridge) signalFiles() (*os.Root, error) { return os.OpenRoot(b.cfg.signalDir()) }

func (b *Bridge) deleteFile(name string) {
	if !strings.HasPrefix(name, "attachments/") {
		return // stickers belong to a pack
	}
	root, err := b.signalFiles()
	if err != nil {
		return
	}
	defer root.Close()
	if err = root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		b.log.Warn().Err(err).Msg("Cannot delete an attachment")
	}
}

// release deletes a file unless a message still needs it. People in the same group share their files.
func (b *Bridge) release(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.accounts {
		if a.chats.needs(name) {
			return
		}
	}
	b.deleteFile(name)
}

// discard deletes a message for good, with its picture.
func (a *Account) discard(e *Entry) error {
	if err := a.chats.remove(e.ID); err != nil {
		return err
	}
	if e.File != "" {
		a.b.release(e.File)
		a.b.pictures.forget()
	}
	return nil
}

// forgetOld deletes messages that disappear, and old ones.
func (a *Account) forgetOld() {
	for {
		a.forgetDue()
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (a *Account) forgetDue() {
	gone, err := a.chats.due(now() - a.b.cfg.Keep.Milliseconds())
	if err != nil {
		if a.ctx.Err() == nil {
			a.log.Err(err).Msg("Cannot look for old messages")
		}
		return
	}
	chats := map[ChatID]bool{}
	for _, e := range gone {
		if err = a.discard(e); err != nil {
			a.log.Err(err).Msg("Cannot delete a message")
		}
		chats[e.Chat] = true
	}
	if len(gone) > 0 {
		a.flushDeleted()
	}
	for chat := range chats {
		a.tell("chat", chat)
	}
}

func (a *Account) flushDeleted() {
	if err := flushDeleted(a.chats.db); err != nil && a.ctx.Err() == nil {
		a.log.Err(err).Msg("Cannot empty the log of the database")
	}
}

// --- notifications ---

// groupPause is how long a group stays quiet after a notification, unless somebody reads it earlier.
const groupPause = 5 * time.Minute

// hushed says whether a message comes in without a notification, as the person wants it for groups. The chat
// still shows it as unread. A mention, or a reply to the person, always notifies.
func (a *Account) hushed(info *ChatInfo, handle int64, mention bool) (bool, error) {
	s := a.b.store.settings(a.User)
	_, group := info.ID.group()
	if mention || !group || s.Groups == groupsAll || s.FavouriteAlerts && info.Choice == choiceFavourite {
		return false, nil
	}
	if s.Groups == groupsMentions {
		return true, nil
	}
	last, err := a.b.store.lastAlert(a.User, handle)
	if err != nil || last == nil || now()-last.At >= groupPause.Milliseconds() {
		return false, err
	}
	e, err := a.chats.entry(last.Event)
	if errors.Is(err, errNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return !e.Read, nil
}

// passesMute says whether a message notifies although its chat is muted in Signal: a mention or a reply to the
// person in a group, unless they turned that off in Signal.
func passesMute(info *ChatInfo, e *Entry) bool {
	if _, group := info.ID.group(); !group || !e.Mention {
		return false
	}
	if e.Reply {
		return info.Phone.Replies
	}
	return info.Phone.Mentions
}

// alert queues a notification for every way this person can be reached.
func (a *Account) alert(e *Entry) {
	a.alerting.Lock()
	defer a.alerting.Unlock()
	info, err := a.chats.info(e.Chat)
	if err != nil || info.off() || info.quiet() && !passesMute(info, e) {
		return
	}
	handle, err := a.b.store.chatHandle(a.User, e.Chat)
	if err != nil {
		a.log.Err(err).Msg("Cannot store chat")
		return
	}
	if hushed, err := a.hushed(info, handle, e.Mention); err != nil {
		a.log.Err(err).Msg("Cannot tell whether to notify") // rather once too often
	} else if hushed {
		a.hushedAt.Store(now())
		return
	}
	// signal-cli hands over what arrived while the bridge was down
	rec := &Alert{Chat: handle, Event: e.ID, At: now(), Catchup: now()-e.At > time.Minute.Milliseconds()}
	if isNew, err := a.b.store.addAlert(a.User, rec); err != nil {
		a.log.Err(err).Msg("Cannot queue notification")
		return
	} else if !isNew {
		return
	}
	in, err := a.incoming(*rec)
	if err != nil {
		return // deleted or disappeared meanwhile
	}
	a.b.hub.publish(a.User, Live{Type: "message", Chat: handle, Message: in})
	go a.b.push.deliver(a.User, in)
}

// --- sending ---

var errPending = errors.New("still sending")

// newTime gives every message a time of its own, because that is its name in Signal.
func (a *Account) newTime() int64 {
	a.timeMu.Lock()
	defer a.timeMu.Unlock()
	a.lastTime = max(now(), a.lastTime+1)
	return a.lastTime
}

const opSent = "sent"

// sending is a message on its way. It goes on when nobody waits for it any more.
type sending struct {
	done chan struct{}
	err  error // once done
}

const (
	// Phones give up on a request after about ten seconds, so they hear before that how it stands
	sendPatience = 7 * time.Second
	sendLife     = 2 * time.Minute
)

// sendOnce sends at most one message per operation ID. Whoever asks again while it is on its way waits for the same
// one. Trying again later uses the same time, so the apps of the others see that it is the same message.
func (a *Account) sendOnce(ctx context.Context, op string, send func(ctx context.Context, at int64) error) error {
	a.sendMu.Lock()
	s := a.sends[op]
	if s == nil {
		s = &sending{done: make(chan struct{})}
		a.sends[op] = s
		go func() {
			ctx, cancel := context.WithTimeout(a.ctx, sendLife)
			defer cancel()
			if s.err = a.sendNow(ctx, op, send); s.err != nil {
				a.log.Warn().Err(s.err).Msg("Cannot send")
			}
			a.sendMu.Lock()
			delete(a.sends, op)
			a.sendMu.Unlock()
			close(s.done)
		}()
	}
	a.sendMu.Unlock()
	select {
	case <-s.done:
		return s.err
	case <-time.After(a.b.patience):
	case <-ctx.Done():
	}
	return errPending
}

func (a *Account) sendNow(ctx context.Context, op string, send func(ctx context.Context, at int64) error) error {
	txn := a.b.store.opTxn(a.User, op)
	if txn == opSent {
		return nil
	}
	at, err := strconv.ParseInt(txn, 10, 64)
	if err != nil {
		at = a.newTime()
		if err = a.b.store.saveOp(a.User, op, strconv.FormatInt(at, 10)); err != nil {
			return err
		}
	}
	if err = send(ctx, at); errors.Is(err, context.DeadlineExceeded) {
		return errPending
	} else if err != nil {
		return err
	}
	return a.b.store.saveOp(a.User, op, opSent)
}

// readAfterSending marks a chat as read in the background: who answers has read it.
func (a *Account) readAfterSending(chat ChatID) {
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 25*time.Second)
		defer cancel()
		if err := a.markRead(ctx, chat, 0); err != nil {
			a.log.Warn().Err(err).Msg("Cannot mark chat as read")
		}
	}()
}

// to addresses a chat for signal-cli.
func (a *Account) to(chat ChatID) map[string]any {
	if group, ok := chat.group(); ok {
		return map[string]any{"groupId": group}
	}
	who, _ := chat.person()
	if who == string(a.User) {
		return map[string]any{"noteToSelf": true}
	}
	return map[string]any{"recipient": []string{who}}
}

type sendResult struct{ Results []struct{ Type string } }

// check says whether a message reached anybody.
func (r *sendResult) check() error {
	for _, one := range r.Results {
		if one.Type == "SUCCESS" {
			return nil
		}
	}
	if len(r.Results) > 0 {
		return errors.New("not sent: " + r.Results[0].Type)
	}
	return nil
}

func (a *Account) sendText(ctx context.Context, op string, chat ChatID, text string, quote *Entry) error {
	return a.sendOnce(ctx, op, func(ctx context.Context, at int64) error {
		info, err := a.chats.info(chat)
		if err != nil {
			return err
		}
		e := &Entry{Chat: chat, Sender: string(a.User), At: at, Kind: kindText, Text: text, Read: true, Expires: info.Expires}
		if e.Expires > 0 {
			e.GoneAt = at + e.Expires*1000
		}
		params := a.to(chat)
		params["message"], params["timestamp"] = text, at
		if quote != nil {
			e.QuoteAt, e.QuoteAuthor, e.QuoteText = quote.At, quote.Sender, shorten(quote.Text, 1000)
			params["quoteTimestamp"], params["quoteAuthor"], params["quoteMessage"] = quote.At, quote.Sender, quote.Text
		}
		var res sendResult
		if err = a.call(ctx, "send", params, &res); err == nil {
			err = res.check()
		}
		if err != nil {
			return err
		}
		if _, err = a.chats.add(e); err != nil {
			return err
		}
		a.tell("chat", chat)
		a.readAfterSending(chat)
		return nil
	})
}

func (a *Account) sendReaction(ctx context.Context, op string, e *Entry, emoji string) error {
	return a.sendOnce(ctx, op, func(ctx context.Context, _ int64) error {
		params := a.to(e.Chat)
		params["emoji"], params["targetAuthor"], params["targetTimestamp"] = emoji, e.Sender, e.At
		var res sendResult
		err := a.call(ctx, "sendReaction", params, &res)
		if err == nil {
			err = res.check()
		}
		if err != nil {
			return err
		}
		if err = a.chats.react(e.ID, string(a.User), emoji); err == nil {
			a.tell("chat", e.Chat)
			a.readAfterSending(e.Chat)
		}
		return err
	})
}

// markRead marks a chat as read, up to the last message the watch had. With 0 that is everything. signal-cli
// tells the other devices, and the senders if the person allows read receipts.
func (a *Account) markRead(ctx context.Context, chat ChatID, msg int64) error {
	upTo := now()
	if msg != 0 {
		e, err := a.chats.entry(msg)
		if errors.Is(err, errNotFound) {
			return nil // it has disappeared
		} else if err != nil {
			return err
		}
		upTo = e.Came
	}
	unread, err := a.chats.unreadUpTo(chat, upTo)
	if err != nil || len(unread) == 0 {
		return err
	}
	times, last := map[string][]int64{}, map[string]int64{}
	for _, e := range unread {
		times[e.Sender] = append(times[e.Sender], e.At)
		last[e.Sender] = e.Came
	}
	for sender, at := range times {
		if err := a.call(ctx, "sendReceipt", map[string]any{"recipient": sender, "targetTimestamp": at, "type": "read"}, nil); err != nil {
			return err
		}
		if _, err = a.chats.setRead(chat, sender, last[sender]); err != nil {
			return err
		}
	}
	a.tell("dismiss", chat)
	return nil
}
