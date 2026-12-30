package main

import (
	"database/sql"
	_ "embed"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Tables and records as signal-cli 0.14.11 writes them, made with its own code.
//
//go:embed testdata/signal-cli.sql
var signalTables string

// signalDB is signal-cli's database for Anna, where a test can change what is muted and pinned.
func signalDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	path := filepath.Join(dir, "signal", "data", "123.d")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	db := must(sql.Open("sqlite3", "file:"+filepath.Join(path, "account.db")+"?_journal_mode=WAL"))
	t.Cleanup(func() { _ = db.Close() })
	_ = must(db.Exec(signalTables))
	_ = must(db.Exec(`INSERT INTO recipient (aci, number) VALUES (?, ?), (?, '+492'), (?, NULL)`, anna, annaNum, ben, clara))
	accounts := `{"accounts":[{"path":"123","environment":"LIVE","number":"` + annaNum + `","uuid":"` + anna + `"}],"version":2}`
	if err := os.WriteFile(filepath.Join(dir, "signal", "data", "accounts.json"), []byte(accounts), 0o600); err != nil {
		t.Fatal(err)
	}
	return db
}

func unhex(s string) []byte { return must(hex.DecodeString(s)) }

var (
	key1 = strings.Repeat("07", 32)
	key2 = strings.Repeat("08", 32)
)

const (
	// GroupV2Record of key1: muted for always
	recordForever = "0a200707070707070707070707070707070707070707070707070707070707070707180130ffffffffffffffff7f"
	// GroupV2Record of key2: muted until a time, no notifications for mentions (the old way to say it) and replies
	recordQuiet = "0a200808080808080808080808080808080808080808080808080808080808080808308080d194b5743801800102"
	// AccountRecord: key2's group and Ben are pinned
	recordAccount = "0a2007070707070707070707070707070707070707070707070707070707070707071204416e6e6172222220080808080808080808080808080808080808080808080808080808080808080872140a121a1022222222222242228222222222222222"
)

func TestReadsPhone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := signalDB(t, dir)
	_ = must(db.Exec(`INSERT INTO group_v2 (group_id, master_key, distribution_id, storage_record) VALUES (x'01', ?, x'01', ?), (x'02', ?, x'02', ?), (x'03', x'03', x'03', NULL)`,
		unhex(key1), unhex(recordForever), unhex(key2), unhex(recordQuiet)))
	_ = must(db.Exec(`UPDATE recipient SET storage_record = ? WHERE aci = ?`, unhex(recordAccount), anna))
	_ = must(db.Exec(`UPDATE recipient SET mute_until = ? WHERE aci = ?`, now()+60_000, clara))
	chats, err := readPhone(filepath.Join(dir, "signal"), anna)
	if err != nil {
		t.Fatal(err)
	}
	for chat, want := range map[ChatID]phoneChat{
		groupChat("AQ=="): {MutedUntil: 1<<63 - 1, Mentions: true, Replies: true},
		groupChat("Ag=="): {MutedUntil: 4000000000000, Pinned: true},
		groupChat("Aw=="): {Mentions: true, Replies: true},
		personChat(ben):   {Pinned: true},
	} {
		if chats[chat] != want {
			t.Errorf("%s: %+v, not %+v", chat, chats[chat], want)
		}
	}
	if !chats[personChat(clara)].muted() || chats[personChat(ben)].muted() {
		t.Error("wrong person muted")
	}
	if _, err = readPhone(filepath.Join(dir, "signal"), ben); err == nil {
		t.Error("read somebody else's chats")
	}
	for _, bad := range []string{"ff", "0a05", "0b", "0affffffffffffffffff01"} {
		if _, err := protoFields(unhex(bad)); err == nil {
			t.Error("read", bad)
		}
	}
}

// aged makes the next look at Signal's settings a fresh one.
func (a *Account) aged() {
	a.phoneMu.Lock()
	a.phoneRead = time.Time{}
	a.phoneMu.Unlock()
}

func TestFollowsPhone(t *testing.T) {
	t.Parallel()
	w, watch := linked(t)
	db := signalDB(t, w.cfg.DataDir)
	_ = must(db.Exec(`INSERT INTO group_v2 (group_id, master_key, distribution_id, storage_record) VALUES (x'47726f7570', ?, x'01', ?)`, unhex(key1), unhex(recordForever)))
	w.anna().aged()
	at := now()
	count := func() int { return len(must(w.store.alertsAfter(anna, 0, 100))) }
	expect := func(what string, n int) {
		t.Helper()
		until(t, what, func() bool { return count() == n })
		time.Sleep(50 * time.Millisecond)
		if count() != n {
			t.Fatal(what, count())
		}
	}
	mention := `"message":"\ufffc","mentions":[{"uuid":"` + anna + `","start":0,"length":1}],` + inGroup()
	reply := `"message":"Yes","quote":{"id":5,"authorUuid":"` + anna + `","text":"?"},` + inGroup()

	w.says(clara, at, `"message":"One",`+inGroup())
	expect("a group muted in Signal", 0)
	if chats := watch.chats(); len(chats) != 1 || chats[0].Fav {
		t.Fatal("a muted chat stays in the list", chats)
	}
	if n := w.anna().unread(); n != 0 {
		t.Fatal("counts a muted chat", n)
	}
	w.says(clara, at+1, mention)
	expect("a mention in it", 1)
	_ = must(db.Exec(`UPDATE group_v2 SET storage_record = ?`, unhex(recordQuiet)))
	w.anna().aged()
	w.says(clara, at+2, mention)
	w.says(clara, at+3, reply)
	expect("mentions and replies turned off in Signal", 1)

	set := func(choice string) {
		t.Helper()
		if err := w.anna().chats.choose(groupChat(family), choice); err != nil {
			t.Fatal(err)
		}
	}
	set(choiceFavourite)
	w.says(clara, at+4, `"message":"Two",`+inGroup())
	expect("overridden", 2)
	if chats := watch.chats(); !chats[0].Fav {
		t.Fatal("no favourite", chats)
	}
	set(choiceMuted)
	if chats := watch.chats(); len(chats) != 0 {
		t.Fatal("not hidden", chats)
	}
	set(asInSignal)
	w.says(clara, at+5, `"message":"Three",`+inGroup())
	expect("as in Signal again", 2)

	_ = must(db.Exec(`UPDATE recipient SET mute_until = ? WHERE aci = ?`, now()-1, ben))
	_ = must(db.Exec(`UPDATE recipient SET storage_record = ? WHERE aci = ?`, unhex(recordAccount), anna))
	w.anna().aged()
	w.says(ben, at+6, `"message":"Direct"`)
	expect("a mute that is over", 3)
	if chats := watch.chats(); !chats[0].Fav || chats[0].Name != "Ben Fischer" {
		t.Fatal("not pinned", chats)
	}
	choices := must(w.anna().choices())
	if c := choices[0]; c.Choice != "" || c.Signal == nil || !c.Signal.Pinned || c.Signal.Muted {
		t.Fatalf("%+v", c)
	}
	if c := choices[1]; c.Signal == nil || !c.Signal.Muted {
		t.Fatalf("%+v", c)
	}

	// When signal-cli changes how it stores this, chats notify as if nothing was muted
	_ = must(db.Exec(`ALTER TABLE group_v2 RENAME TO group_v3`))
	w.anna().aged()
	w.says(clara, at+7, mention)
	expect("unknown", 4)
}

func TestOldChoicesStay(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "old.db")
	db := must(sql.Open("sqlite3", path))
	_ = must(db.Exec(`CREATE TABLE chat (id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', favourite INTEGER NOT NULL DEFAULT 0,
		muted INTEGER NOT NULL DEFAULT 0, hidden INTEGER NOT NULL DEFAULT 0, expires INTEGER NOT NULL DEFAULT 0);
		INSERT INTO chat (id, favourite, muted) VALUES ('g:f', 1, 0), ('g:m', 0, 1), ('g:n', 0, 0)`))
	_ = db.Close()
	for range 2 {
		chats := must(openChats(path))
		for chat, want := range map[ChatID]string{"g:f": choiceFavourite, "g:m": choiceMuted, "g:n": asInSignal} {
			if i := must(chats.info(chat)); i.Choice != want {
				t.Error(chat, i.Choice)
			}
		}
		_ = chats.db.Close()
	}
}
