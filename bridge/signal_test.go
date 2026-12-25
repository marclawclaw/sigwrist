package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// startSignal runs a shell script in place of signal-cli.
func startSignal(t *testing.T, script string, receive func(string, json.RawMessage)) *signalCLI {
	t.Helper()
	path := filepath.Join(t.TempDir(), "signal-cli")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return runSignal(t, path, receive)
}

func runSignal(t *testing.T, path string, receive func(string, json.RawMessage)) *signalCLI {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := newSignalCLI(path, t.TempDir(), zerolog.Nop(), receive)
	done := make(chan struct{})
	go func() { s.run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		s.mu.Lock()
		up := s.in != nil
		s.mu.Unlock()
		if up {
			return s
		}
	}
	t.Fatal("did not start")
	return nil
}

func soon(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func TestSignalAnswersAndMessages(t *testing.T) {
	got := make(chan string, 1)
	s := startSignal(t, `read a; read b
echo 'not json'
echo '{"jsonrpc":"2.0","method":"receive","params":{"account":"+491","envelope":{"timestamp":5}}}'
echo '{"jsonrpc":"2.0","id":"2","error":{"code":-1,"message":"no"}}'
echo '{"jsonrpc":"2.0","id":"1","result":{"timestamp":999}}'
cat >/dev/null`, func(account string, e json.RawMessage) { got <- account + string(e) })
	first := make(chan error, 1)
	var out struct{ Timestamp int64 }
	go func() { first <- s.call(soon(t, 5*time.Second), "send", nil, &out) }()
	for { // the second must come second, as the answers are swapped
		s.mu.Lock()
		n := s.next
		s.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	var refused *signalError
	if err := s.call(soon(t, 5*time.Second), "send", nil, nil); !errors.As(err, &refused) || refused.Message != "no" {
		t.Fatal(err)
	}
	if err := <-first; err != nil || out.Timestamp != 999 {
		t.Fatal(err, out)
	}
	if m := <-got; m != `+491{"timestamp":5}` {
		t.Fatal(m)
	}
}

func TestSignalStopsWhileWaiting(t *testing.T) {
	s := startSignal(t, `read a; exit 1`, nil)
	if err := s.call(soon(t, 5*time.Second), "send", nil, nil); !errors.Is(err, errSignalDown) {
		t.Fatal(err)
	}
}

func TestSignalTimeout(t *testing.T) {
	s := startSignal(t, `cat >/dev/null`, nil)
	if err := s.call(soon(t, 50*time.Millisecond), "send", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) != 0 {
		t.Fatal("still waiting")
	}
}

// With SIGNAL_CLI set, the real program is tried as well. It has no account, so it contacts nobody.
func TestRealSignalCLI(t *testing.T) {
	path := os.Getenv("SIGNAL_CLI")
	if path == "" {
		t.Skip("SIGNAL_CLI is not set")
	}
	s := runSignal(t, path, nil)
	var v struct{ Version string }
	if err := s.call(soon(t, 30*time.Second), "version", nil, &v); err != nil || !strings.HasPrefix(v.Version, "0.") {
		t.Fatal(err, v)
	}
	var accounts []any
	if err := s.call(soon(t, 30*time.Second), "listAccounts", nil, &accounts); err != nil || len(accounts) != 0 {
		t.Fatal(err, accounts)
	}
}

func TestSlowAnswerIsLogged(t *testing.T) {
	var log bytes.Buffer
	s := newSignalCLI("", "", zerolog.New(&log), nil)
	s.slow = 10 * time.Millisecond
	in, out := io.Pipe()
	defer in.Close()
	s.in = out
	go func() { _, _ = bufio.NewReader(in).ReadString('\n') }()
	go func() { time.Sleep(50 * time.Millisecond); s.handle([]byte(`{"id":"1","result":{}}`)) }()
	if err := s.call(soon(t, 5*time.Second), "send", map[string]any{"message": "private"}, nil); err != nil {
		t.Fatal(err)
	}
	if l := log.String(); !strings.Contains(l, "has not answered yet") || !strings.Contains(l, "at last") || !strings.Contains(l, `"send"`) || strings.Contains(l, "private") {
		t.Fatal(l)
	}
}
