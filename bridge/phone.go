package main

import (
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Signal shares with linked devices which chats somebody muted and pinned. signal-cli stores that, but none of its
// commands tells it, so it is read from signal-cli's database, and never written.

// phoneChat is how somebody has a chat in Signal.
type phoneChat struct {
	Pinned            bool
	MutedUntil        int64 // in milliseconds, far in the future for always
	Mentions, Replies bool  // notify although the group is muted
}

func (p phoneChat) muted() bool { return p.MutedUntil > now() }

// phoneFresh is how long the answer of phone is good for.
const phoneFresh = 3 * time.Second

// phone says how somebody has their chats in Signal, or nil if that cannot be told. Then every chat notifies:
// rather once too often than never.
func (a *Account) phone() map[ChatID]phoneChat {
	a.phoneMu.Lock()
	defer a.phoneMu.Unlock()
	if !a.phoneRead.IsZero() && time.Since(a.phoneRead) < phoneFresh {
		return a.phoneChats
	}
	chats, err := readPhone(a.b.cfg.signalDir(), a.User)
	if failed := err != nil; failed != a.phoneFailed {
		if a.phoneFailed = failed; failed {
			a.log.Warn().Err(err).Msg("Cannot read which chats are muted in Signal")
		}
	}
	a.phoneChats, a.phoneRead = chats, time.Now()
	return chats
}

func readPhone(dir string, user UserID) (map[ChatID]phoneChat, error) {
	dir = filepath.Join(dir, "data")
	raw, err := os.ReadFile(filepath.Join(dir, "accounts.json"))
	if err != nil {
		return nil, err
	}
	var known struct{ Accounts []struct{ Path, UUID string } }
	if err = json.Unmarshal(raw, &known); err != nil {
		return nil, err
	}
	for _, k := range known.Accounts {
		if k.UUID == string(user) && k.Path != "" {
			return readPhoneDB(filepath.Join(dir, filepath.Base(k.Path)+".d", "account.db"), user)
		}
	}
	return nil, errors.New("signal-cli has no such account")
}

func readPhoneDB(path string, user UserID) (map[ChatID]phoneChat, error) {
	db, err := sql.Open("sqlite3", "file:"+path+"?mode=ro&_busy_timeout=2000")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	chats := map[ChatID]phoneChat{}

	var own []byte
	if err = db.QueryRow(`SELECT storage_record FROM recipient WHERE aci = ?`, user).Scan(&own); err != nil {
		return nil, err
	}
	account, err := protoFields(own)
	if err != nil {
		return nil, err
	}

	byNumber := map[string]ChatID{}
	err = eachRow(db, `SELECT COALESCE(aci, number), COALESCE(number, ''), mute_until FROM recipient WHERE COALESCE(aci, number) IS NOT NULL`, func(rows *sql.Rows) error {
		var id, number string
		var until int64
		if err := rows.Scan(&id, &number, &until); err != nil {
			return err
		}
		chats[personChat(id)] = phoneChat{MutedUntil: until}
		byNumber[number] = personChat(id)
		return nil
	})
	if err != nil {
		return nil, err
	}

	byKey := map[string]ChatID{}
	err = eachRow(db, `SELECT group_id, master_key, storage_record FROM group_v2 UNION ALL SELECT group_id, NULL, storage_record FROM group_v1`, func(rows *sql.Rows) error {
		var id, key, record []byte
		if err := rows.Scan(&id, &key, &record); err != nil {
			return err
		}
		chat := groupChat(base64.StdEncoding.EncodeToString(id))
		if key != nil {
			byKey[string(key)] = chat
		}
		f, err := protoFields(record) // GroupV2Record or GroupV1Record of Signal's StorageService.proto
		if err != nil {
			return err
		}
		chats[chat] = phoneChat{
			MutedUntil: int64(min(f.number(6), 1<<63-1)),
			Mentions:   optional(f.number(15), f.number(7) == 0 && optional(account.number(57), true)),
			Replies:    optional(f.number(16), optional(account.number(58), true)),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, p := range account[14] { // AccountRecord.pinnedConversations
		pin, err := protoFields(p.bytes)
		if err != nil {
			return nil, err
		}
		var chat ChatID
		if key := pin.bytes(4); key != nil {
			chat = byKey[string(key)]
		} else if id := pin.bytes(3); id != nil {
			chat = groupChat(base64.StdEncoding.EncodeToString(id))
		} else if raw := pin.bytes(1); raw != nil {
			who, err := protoFields(raw)
			if err != nil {
				return nil, err
			}
			if id := who.bytes(3); len(id) == 16 {
				h := hex.EncodeToString(id)
				chat = personChat(h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:])
			} else if id := who.bytes(1); id != nil {
				chat = personChat(string(id))
			} else {
				chat = byNumber[string(who.bytes(2))]
			}
		}
		if c, ok := chats[chat]; ok {
			c.Pinned = true
			chats[chat] = c
		}
	}
	return chats, nil
}

func eachRow(db *sql.DB, query string, f func(*sql.Rows) error) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = f(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// optional reads an OptionalBool: 1 is yes, 2 is no.
func optional(v uint64, unset bool) bool { return v == 1 || v != 2 && unset }

// protoFields takes a Protocol Buffers message apart, for the few fields needed here.
func protoFields(b []byte) (protoMessage, error) {
	m := protoMessage{}
	bad := errors.New("cannot read a record of Signal")
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return nil, bad
		}
		b = b[n:]
		var v protoValue
		size := uint64(0)
		switch tag & 7 {
		case 0:
			if v.number, n = binary.Uvarint(b); n <= 0 {
				return nil, bad
			}
			b = b[n:]
		case 1:
			size = 8
		case 2:
			if size, n = binary.Uvarint(b); n <= 0 {
				return nil, bad
			}
			b = b[n:]
		case 5:
			size = 4
		default:
			return nil, bad
		}
		if size > uint64(len(b)) {
			return nil, bad
		}
		if tag&7 != 0 {
			v.bytes, b = b[:size:size], b[size:]
		}
		m[tag>>3] = append(m[tag>>3], v)
	}
	return m, nil
}

type protoValue struct {
	number uint64
	bytes  []byte
}

type protoMessage map[uint64][]protoValue

func (m protoMessage) last(field uint64) (v protoValue) {
	if all := m[field]; len(all) > 0 {
		v = all[len(all)-1]
	}
	return
}
func (m protoMessage) number(field uint64) uint64 { return m.last(field).number }
func (m protoMessage) bytes(field uint64) []byte  { return m.last(field).bytes }
