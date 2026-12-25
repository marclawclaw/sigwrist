// Signal Pebble bridge: a linked Signal device that lives on your server and feeds Pebble watches.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog"
)

type Bridge struct {
	cfg      *Config
	log      zerolog.Logger
	store    *Store
	hub      *Hub
	push     *Push
	limit    *limiter
	pairs    *pairings
	pictures pictures
	links    *links
	app      struct {
		sync.Mutex
		from time.Time
		made []byte
	}
	signal Signal
	ctx    context.Context

	patience time.Duration // how long a request waits for a message to be sent
	members  sync.Mutex    // held while somebody joins or leaves
	warned   sync.Once
	mu       sync.Mutex
	accounts map[UserID]*Account
}

func (b *Bridge) account(user UserID) *Account {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.accounts[user]
}

func (b *Bridge) addAccount(a *Account) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.accounts[a.User] = a
}

// dropAccount stops an account and deletes its chats and keys from the server.
// With forget, linked watches, phones and push subscriptions go as well.
func (b *Bridge) dropAccount(a *Account, forget bool) {
	b.members.Lock()
	defer b.members.Unlock()
	b.drop(a, forget)
}

func (b *Bridge) drop(a *Account, forget bool) {
	b.mu.Lock()
	current := b.accounts[a.User] == a
	if current {
		delete(b.accounts, a.User)
	}
	b.mu.Unlock()
	if !current {
		return // gone already, and perhaps linked anew: that is not to be deleted
	}
	files, err := a.chats.files()
	if err != nil {
		b.log.Err(err).Msg("Cannot tell which files to delete")
	}
	a.close()
	for _, f := range files {
		b.release(f)
	}
	b.deleteChats(a.User)
	b.sweepAll()
	_ = b.store.deactivateUser(a.User)
	b.pictures.forget()
	if forget {
		for _, table := range []string{"device", "push", "chat", "op"} {
			_, _ = b.store.db.Exec(`DELETE FROM `+table+` WHERE user_id = ?`, a.User)
		}
		_, _ = b.store.db.Exec(`DELETE FROM user WHERE id = ?`, a.User)
		_, _ = b.store.db.Exec(`DELETE FROM kv WHERE key = ?`, "number/"+string(a.User))
	}
	if err := flushDeleted(b.store.db); err != nil {
		b.log.Err(err).Msg("Cannot empty the log of the database")
	}
	b.hub.publish(a.User, Live{Type: liveCheck})
}

// sweepAll deletes every file if nobody is left. Otherwise files that belong to no message go a little later, as they
// may be somebody else's that have only just come.
func (b *Bridge) sweepAll() {
	b.mu.Lock()
	empty := len(b.accounts) == 0
	b.mu.Unlock()
	if empty {
		b.sweep(0, maxFiles)
	}
}

func (b *Bridge) deleteChats(user UserID) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(b.dbPath(user) + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			b.log.Err(err).Msg("Cannot delete database")
		}
	}
}

// allowed says whether somebody may still use this bridge.
func (b *Bridge) allowed(user UserID) bool {
	return b.cfg.allowed(b.store.getKV("number/"+string(user)), user)
}

// received passes an event of signal-cli on to the account it is for.
func (b *Bridge) received(account string, envelope json.RawMessage) {
	b.mu.Lock()
	a := b.accounts[UserID(account)]
	for _, other := range b.accounts {
		if a == nil && account != "" && other.number == account {
			a = other
		}
	}
	b.mu.Unlock()
	if a != nil {
		a.received(envelope)
	}
}

// startBridge opens the stored data. connect makes the Signal client, which hands over events with its argument.
func startBridge(ctx context.Context, cfg *Config, log zerolog.Logger, connect func(func(string, json.RawMessage)) Signal) (*Bridge, error) {
	for _, dir := range []string{filepath.Join(cfg.DataDir, "users"), cfg.signalDir()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	store, err := openStore(cfg.DataDir, cfg.MasterKey)
	if err != nil {
		return nil, err
	}
	b := &Bridge{cfg: cfg, log: log, store: store, hub: newHub(), limit: newLimiter(), pairs: newPairings(),
		links: newLinks(), patience: sendPatience, ctx: ctx, accounts: map[UserID]*Account{}}
	if b.push, err = newPush(b); err != nil {
		return nil, err
	}
	users, err := store.activeUsers()
	if err != nil {
		return nil, err
	}
	for _, user := range users {
		if !b.allowed(user) {
			log.Warn().Str("user", string(user)).Msg("No longer allowed: not starting, and deleting the stored chats")
			b.deleteChats(user) // or messages that should disappear would stay
			continue
		}
		a, err := b.newAccount(user)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", user, err)
		}
		b.addAccount(a)
	}
	b.signal = connect(b.received) // only now, as events come in at once
	for _, a := range b.accounts {
		a.begin()
	}
	go store.cleanup(ctx)
	go b.watchAccounts()
	go b.keepTidy()
	log.Info().Int("users", len(users)).Stringer("url", cfg.BaseURL).Msg("Bridge started")
	return b, nil
}

// watchAccounts notices when somebody removes this device in Signal on their phone.
func (b *Bridge) watchAccounts() {
	for wait := 5 * time.Second; ; {
		select {
		case <-b.ctx.Done():
			return
		case <-time.After(wait):
		}
		if b.checkAccounts() == nil {
			wait = 10 * time.Minute
		}
	}
}

func (b *Bridge) checkAccounts() error {
	b.mu.Lock()
	before := slices.Collect(maps.Values(b.accounts))
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(b.ctx, 30*time.Second)
	defer cancel()
	var known []struct{ Number, ACI string }
	if err := b.signal.call(ctx, "listAccounts", nil, &known); err != nil {
		return err
	}
	for _, a := range before {
		if !slices.ContainsFunc(known, func(k struct{ Number, ACI string }) bool {
			return k.ACI == string(a.User) || k.Number != "" && k.Number == a.number
		}) {
			a.log.Warn().Msg("Signal ended this link")
			b.push.signInAgain(a.User)
			b.dropAccount(a, false)
		}
	}
	return nil
}

func (b *Bridge) stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.accounts {
		a.close()
	}
	_ = b.store.db.Close()
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	level, err := zerolog.ParseLevel(cfg.LogLevel)
	if err != nil {
		return err
	}
	log := zerolog.New(zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: time.DateTime, NoColor: true}).Level(level).With().Timestamp().Logger()
	zerolog.DefaultContextLogger = &log
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	b, err := startBridge(ctx, cfg, log, func(receive func(string, json.RawMessage)) Signal {
		cli := newSignalCLI(cfg.SignalCLI, cfg.signalDir(), log, receive)
		go cli.run(ctx)
		return cli
	})
	if err != nil {
		return err
	}
	defer b.stop()
	srv := &http.Server{Addr: cfg.Listen, Handler: b.routes(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 5 * time.Minute, // live connections are not counted, inbox requests wait less than one
		IdleTimeout:  2 * time.Minute}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	log.Info().Str("address", cfg.Listen).Msg("Listening")
	if err = srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		c := http.Client{Timeout: 3 * time.Second}
		resp, err := c.Get("http://127.0.0.1" + envOr("LISTEN", ":8080") + "/healthz")
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "signal-pebble:", err)
		os.Exit(1)
	}
}
