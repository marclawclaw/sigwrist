# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Signal Pebble puts Signal chats on Pebble watches (Pebble Time 2 = `emery`, Pebble Round 2 = `gabbro`, Pebble 2 Duo = `flint`).
It is a fork of Wristrix (Matrix; remote `upstream`). Three parts: a self-hosted Go server (the *bridge*), a Pebble watch app
(C + PebbleKit JS), and an Android app (Kotlin).

## Commands

```sh
cd bridge
test -z "$(gofmt -l .)"                      # CI fails on unformatted code
go vet . && go test -race .                  # end-to-end tests use a pretend Signal
SIGNAL_CLI=/path/to/signal-cli go test .     # also tries the real signal-cli, without an account
go test -run TestName .                      # one test

# Phone-side JS of the watch app (no npm install needed, plain node:test)
node --test watch/test/*.test.js
cd watch && pebble build                     # Pebble SDK
```

- `./build.sh [apps]` builds both apps and the bridge image in Docker. The image needs the apps in `dist/` first.
- `test/fake-signal-cli` stands in for signal-cli with invented people: start the bridge with `SIGNAL_CLI` set to its full path
  and `ALLOWED_ACCOUNTS=+15550100`, plus a `SETUP_PASSWORD`, then use the web page and `pebble install --emulator emery`.

## Architecture

**Bridge (`bridge/`, single `package main`).** `signal.go` runs one `signal-cli jsonRpc` child for all accounts over
stdin/stdout, behind the small `Signal` interface: keep everything Signal-specific there, as a version without a server may
come later. signal-cli keeps no history, so `chats.go` is the message store, one SQLite file per user; `store.go` holds the bridge's own data (users, devices, push
subscriptions, notification queue). `Bridge` (main.go) owns per-user `Account`s (account.go). `received()` runs on the
goroutine that reads from signal-cli and must never call signal-cli, or both wait forever.
`link.go`: linking by QR code, the allowlist, and sign-in with a code sent to Note to Self. `ids.go`: chat IDs are `g:<group>`
or `u:<account ID>`. `api.go` has all HTTP routes: `/web/*` for the page in `bridge/web/`, `/api/*` for watches and phones.
`hub.go` fans live events out to connected devices and dedupes so a message buzzes once. `hushed()` in account.go decides which
messages notify, for all devices: clients don't repeat that decision.
`push.go` does Web Push. `/get/{file}` (download.go) serves the `.pbw`/`.apk`, rewriting the `.pbw` so it carries this
bridge's address (the placeholder `https://bridge.invalid` in the JS). Config is all env vars (config.go, `deploy/.env.example`).

Promises to users that code must keep: disappearing messages are deleted on time, view-once content is never stored, message
content and codes are never logged, only `ALLOWED_ACCOUNTS` can link and only with `SETUP_PASSWORD`, `TRUST_PROXY` is off by default. `files.go` deletes what
signal-cli downloads and no message needs. Requests that need a long secret have no rate limit (`free`), because strangers could
use one to lock people out.

**Bridge → watch text pipeline.** The watch has tight memory and limited fonts, so the bridge prepares text: `glyphs.go`
replaces characters the watch fonts can't draw; `rich.go` encodes formatting as one-byte marks that `watch/src/c/rich.c`
decodes (each mark toggles); `picture.go` converts images to the watch's palette/size.

**Watch app (`watch/`).** `src/pkjs/` runs on the phone inside the Pebble app: `core.js` (logic, dependency-injected so it is
testable in node) + `index.js` (wiring to Pebble/XHR/WebSocket) + `protocol.js` (message types, chunking, byte limits).
`src/c/` is the watch side, one file per window. `src/plugin/plugin.js` is a separate Pebble-app plugin (unread count and
replies from notifications, the iPhone path); it is stateless between runs and keeps everything in localStorage.
`src/config/settings.html` is the settings page. `src/c/keyboard/` is a vendored keyboard (own LICENSE/README).

**The watch protocol is defined twice and must stay in sync:** `watch/src/pkjs/protocol.js` and `watch/src/c/app.h`
(message types, flags, byte limits like `TEXT_LEN`, `MAX_MESSAGES`, `TEXTS_LEN`; `flint` has smaller limits).
`messageKeys` in `watch/package.json` must match too. The `LOOK_*` flags of `app.h` are plain numbers in `Core.prototype.look`
(`core.js`), and the accent colours are numbered as in `look.c`. Records use `\x1e`/`\x1f` separators; lengths are UTF-8 bytes.

**Android (`android/`).** Background `BridgeService` holds the live connection; `Rules.kt` decides whether a message opens the
watch app, becomes a notification, or stays quiet (unit-tested in `RulesTest.kt`); `WatchLink.kt` talks to the Pebble app.
`fakepebble/` is a stand-in Pebble app for the emulator test.

Security rule present in both `core.js` (`secure()`) and `plugin.js`: plain `http` bridge addresses are only allowed for
local-network hosts; everything else is upgraded to https. Change both together.

## Conventions

- One version for everything: `version` in `watch/package.json` (Android reads it too). `android/signing/` holds the key that
  updates must be signed with: never delete or regenerate it.
- Never use Signal's logo or suggest that Signal made this. Credit Wristrix; everything stays AGPL-3.0.
- UI strings exist in English and German (web page, watch, Android `values-de`); add both.
- Releases are described in README, "Releasing". Never upload a `.pbw` that came from a bridge to the store: it has that bridge's
  address in it. Local tags are Wristrix's: never `git push --tags`.
- User-facing docs (README.md, PRIVACY.md, `store/listing.md`) and code comments are written in short, plain language that
  describes behaviour from the wearer's point of view; match that style.
