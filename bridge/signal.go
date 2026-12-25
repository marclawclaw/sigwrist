package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

// Signal is all the bridge needs from a Signal client. signal-cli is behind it today. A version that runs
// on the phone can bring another client and keep the rest.
type Signal interface {
	// call runs a command and decodes its answer into out, unless that is nil.
	call(ctx context.Context, method string, params map[string]any, out any) error
	// up says whether it is running.
	up() bool
}

var errSignalDown = errors.New("signal-cli is not running")

// signalError is what signal-cli says when it refuses a command.
type signalError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *signalError) Error() string { return fmt.Sprintf("signal-cli: %s (%d)", e.Message, e.Code) }

type rpcAnswer struct {
	Result json.RawMessage
	err    error
}

// signalCLI runs signal-cli as a child process and talks to it over its standard input and output. It has no
// login of its own, so it must never listen on a port.
type signalCLI struct {
	path, dir string
	log       zerolog.Logger
	receive   func(account string, envelope json.RawMessage) // called in order, one at a time
	slow      time.Duration                                  // after this an answer is late enough for the log

	mu      sync.Mutex
	in      io.WriteCloser // nil while it is not running
	next    int
	pending map[string]chan rpcAnswer
}

func newSignalCLI(path, dir string, log zerolog.Logger, receive func(string, json.RawMessage)) *signalCLI {
	return &signalCLI{path: path, dir: dir, log: log, receive: receive, slow: 10 * time.Second, pending: map[string]chan rpcAnswer{}}
}

// run keeps signal-cli going until the context ends.
func (s *signalCLI) run(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		err := s.once(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		s.log.Error().Err(err).Dur("retry_in", wait).Msg("signal-cli stopped")
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
}

func (s *signalCLI) once(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, s.path, "--config", s.dir, "jsonRpc", "--ignore-stories", "--ignore-avatars")
	cmd.WaitDelay = 5 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = signalLog{s.log}
	if err = cmd.Start(); err != nil {
		return err
	}
	s.mu.Lock()
	s.in = in
	s.mu.Unlock()
	s.read(out)
	s.mu.Lock()
	s.in = nil
	for id, ch := range s.pending {
		ch <- rpcAnswer{err: errSignalDown}
		delete(s.pending, id)
	}
	s.mu.Unlock()
	_ = in.Close()
	if err = cmd.Wait(); err == nil {
		err = errors.New("exited")
	}
	return err
}

func (s *signalCLI) read(out io.Reader) {
	r := bufio.NewReader(out)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 1 {
			s.handle(line)
		}
		if err != nil {
			return
		}
	}
}

func (s *signalCLI) handle(line []byte) {
	var m struct {
		ID     *string
		Method string
		Params json.RawMessage
		Result json.RawMessage
		Error  *signalError
	}
	if err := json.Unmarshal(line, &m); err != nil {
		s.log.Warn().Err(err).Msg("Cannot read an answer of signal-cli") // never the line, it may be a message
		return
	}
	if m.Method == "receive" {
		var p struct {
			Account  string
			Envelope json.RawMessage
		}
		if json.Unmarshal(m.Params, &p) == nil && len(p.Envelope) > 0 {
			s.receive(p.Account, p.Envelope)
		}
		return
	}
	if m.ID == nil {
		return
	}
	s.mu.Lock()
	ch := s.pending[*m.ID]
	delete(s.pending, *m.ID)
	s.mu.Unlock()
	if ch == nil {
		return // nobody waits any more
	}
	if m.Error != nil {
		ch <- rpcAnswer{err: m.Error}
	} else {
		ch <- rpcAnswer{Result: m.Result}
	}
}

func (s *signalCLI) call(ctx context.Context, method string, params map[string]any, out any) error {
	ch := make(chan rpcAnswer, 1)
	s.mu.Lock()
	if s.in == nil {
		s.mu.Unlock()
		return errSignalDown
	}
	s.next++
	id := strconv.Itoa(s.next)
	line, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err == nil {
		s.pending[id] = ch
		if _, err = s.in.Write(append(line, '\n')); err != nil {
			delete(s.pending, id)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	began := time.Now()
	slow := time.NewTimer(s.slow)
	defer slow.Stop()
	if method == "finishLink" {
		slow.Stop() // waits for somebody to scan the code
	}
	late := false
wait:
	select {
	case <-slow.C:
		late = true
		// Never the parameters: they hold the message
		s.log.Warn().Str("method", method).Stringer("after", s.slow).Msg("signal-cli has not answered yet")
		goto wait
	case a := <-ch:
		if late {
			s.log.Info().Str("method", method).Stringer("after", time.Since(began).Round(time.Second)).Msg("signal-cli has answered at last")
		}
		if a.err != nil || out == nil {
			return a.err
		}
		return json.Unmarshal(a.Result, out)
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return ctx.Err()
	}
}

func (s *signalCLI) up() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.in != nil
}

// signalLog passes on what signal-cli reports, only when debugging: it can name people.
type signalLog struct{ log zerolog.Logger }

func (l signalLog) Write(p []byte) (int, error) {
	l.log.Debug().Str("component", "signal-cli").Msg(string(p))
	return len(p), nil
}
