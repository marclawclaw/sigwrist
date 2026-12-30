# Sigwrist

**Signal chats on your wrist, ready to answer.** For Pebble Time 2, Pebble Round 2 and Pebble 2 Duo.

> Unofficial. Not made, checked or supported by Signal Messenger or the Signal Foundation.
> Early version: linking, messages, groups, photos and reactions work with a real account on a real Pebble Time 2. The Pebble
> Round 2, the Pebble 2 Duo and most other things were only tested with pretend chats in emulators.

- **Answer in seconds.** Hold one button and speak. Or pick a quick reply, or react with an emoji.
- **Whole conversations,** with photos you can zoom into.
- **Write to anyone** in your contacts and groups by saying their name.
- **Read once.** What you read on the watch is read on your phone.
- **Yours.** No central server, no tracking, open source.

It consists of a small server of your own (the *bridge*), a watch app, and an Android app. The bridge is a linked device of
your Signal account, like Signal on a computer. It uses [signal-cli](https://github.com/AsamK/signal-cli) for that.

| | Android | iPhone |
|---|---|---|
| New message | The chat opens on the watch by itself | Signal's own notification |
| Reply by voice, quick reply, reaction | One button in the opened chat | Open Sigwrist, the chat is in front |

Languages: English and German.

## Before you start

- **Whoever runs the bridge can read the chats of the people who use it.** It has to decrypt messages to show them on a watch,
  and it stores them. With the bridge's data, somebody can also read and send messages as you until you remove the
  linked device. Treat that server like your unlocked phone.
- **Keep it off the public internet if you can.** The safest place is your home network with a VPN such as Tailscale or
  WireGuard on your phone. If it has to be public, put it behind a reverse proxy with https.
- Signal gives linked devices of this kind no older messages. Chats appear with their first new message.
- signal-cli is not made by Signal either. When Signal changes something, the bridge may need an update to go on working.

More in [Privacy](PRIVACY.md).

## Run the bridge

You need Docker, on an Intel or AMD computer or on 64-bit ARM, such as a Raspberry Pi. The image is ready-made and brings the
watch app and the Android app along.

```sh
git clone https://github.com/marclawclaw/sigwrist.git && cd sigwrist
cp deploy/.env.example deploy/.env           # then edit it, see below
mkdir -m 700 deploy/secrets && openssl rand -base64 32 > deploy/secrets/master_key
chmod 644 deploy/secrets/master_key          # the container's own user has to read it; the folder stays closed
docker compose -f deploy/compose.yaml up -d
```

To update: `git pull`, then `docker compose -f deploy/compose.yaml pull`, then the last line again.

In `deploy/.env`, set these:

- `BASE_URL`: the address your phone uses, such as `https://pebble.example.org`. Plain http only works for addresses in your
  home network. With Tailscale, `tailscale serve --bg 8080` gives the bridge an https address that only your devices reach.
- `ALLOWED_ACCOUNTS`: your phone number with country code, or your account ID. Nobody else can link.
- `SETUP_PASSWORD`: a random password, for example from `openssl rand -hex 16`. The page asks for it before anybody can link an
  account or get a sign-in code. Give it only to the people in `ALLOWED_ACCOUNTS`.

The bridge listens on `127.0.0.1:8080`. Point your reverse proxy there: [Caddy](deploy/Caddyfile.example),
[nginx](deploy/nginx.example.conf), and set `TRUST_PROXY=true`, or strangers can use up
the limits for everybody. WebSockets have to work, and connections that are silent for five minutes must stay open.
All settings are in [.env.example](deploy/.env.example).

Keep the data volume and the key private. A backup of both is as good as a linked device.

### Build it yourself

`./build.sh` makes both apps and the image `sigwrist` with Docker. Then set `IMAGE=sigwrist` in `deploy/.env`. This needs an Intel or
AMD computer: the tools for the watch and Android apps aren't made for ARM. For an image for ARM, copy the two apps from `dist/`
over and run `docker build -t sigwrist .` there. That compiles Signal's library, which takes long and needs a lot of memory.

An Android app that you built has your own signature. To change between it and the one from GitHub, uninstall it first.

### Small servers and no Docker

With one account, signal-cli and the bridge have run on about 115 MB, plus file cache, on a server with 1 GB. These settings
make signal-cli use less. Large attachments and heavy use are not tested with them:

```
JAVA_OPTS=-Xmx160m -Xss512k -XX:+UseSerialGC -XX:TieredStopAtLevel=1 -XX:MaxMetaspaceSize=128m -XX:ReservedCodeCacheSize=48m
```

This works with signal-cli's own release, as in the image. Some packages of it ignore `JAVA_OPTS`; there use `JAVA_TOOL_OPTIONS`.

Without Docker you need Java 25 and signal-cli, `go build` in `bridge/`, and both apps from the
[latest release](https://github.com/marclawclaw/sigwrist/releases/latest). Run the bridge as a user of its own, with the
variables of [.env.example](deploy/.env.example) and also `SIGNAL_CLI` (the path of the program), `DATA_DIR`, `DOWNLOAD_DIR` (the
folder with both apps) and `LISTEN=127.0.0.1:8080`. `MASTER_KEY_FILE` and `SETUP_PASSWORD_FILE` take the secrets from files.

**Use the Java version of signal-cli, not the one called "native".** With native 0.14.11, messages to others got stuck without
an error, while Note to Self still worked. If messages don't go out, look for "signal-cli has not answered yet" in the
bridge's log.

## Set up your watch

1. Open the bridge's address **on a second screen**, such as a computer. Enter the setup password and tap
   **Show the code**. On your phone, open Signal →
   Settings → Linked devices → **Link new device** and scan it. Choose not to transfer messages.
2. Open the same address on your phone and sign in with the setup password and a code, which arrives in your own **Note to Self** chat.
3. Tap **Install the watch app** and choose the Pebble app. That copy knows the address of your bridge. Open it on the watch
   and type the six digits it shows into the page. You can also get the watch app from the [Pebble appstore](https://apps.repebble.com/1d8486d1b02c4333a771f634):
   then first enter the address of your bridge in its settings in the Pebble app.
4. Android: [install the Android app with Obtainium](#android-app-with-obtainium), then tap **Connect this phone** on the page. Allow the
   app to run in the background. Then mute Signal in the Pebble app's notification settings, or every message shows up twice on the watch.
5. Tap **Send a test message**.

The page can also sign out all other browsers, and remove a lost watch or phone.

**To stop using it,** tap **Unlink and delete everything** on the page. Then remove *Sigwrist* in Signal under Linked
devices as well: a linked device can't take itself off that list. If you lose the server, do this at once.

### Android app with Obtainium

The app is not on Google Play. We recommend [Obtainium](https://github.com/ImranR98/Obtainium): it installs the app from GitHub and
tells you about new versions. With Obtainium on your phone, tap this there:

[<img src="https://raw.githubusercontent.com/ImranR98/Obtainium/main/assets/graphics/badge_obtainium.png" alt="Get it on Obtainium" height="80">](https://apps.obtainium.imranr.dev/redirect?r=obtainium://add/https://github.com/marclawclaw/sigwrist)

1. Confirm that you want to add the app. If the badge doesn't work, open **Add App** in Obtainium, enter
   `https://github.com/marclawclaw/sigwrist` and tap **Add**.
2. Tap **Install**. Android asks once whether Obtainium may install apps.
3. Open your bridge's page on the phone and tap **Connect this phone**.

**Without Obtainium,** choose **Download the APK** on your bridge's page. With the ready-made image that is the very same file as in
the GitHub release of that version, with the same signature. But nothing tells you about updates: after updating the bridge,
download it again. You can add it to Obtainium later in the same way as above and stay connected.

Either way, update the bridge first, then the app.

Obtainium only looks after the Android app. The watch app comes from your bridge's page or the Pebble appstore.

To check that the app is genuine, copy this and paste it into [AppVerifier](https://github.com/soupslurpr/AppVerifier):

```
org.sigwrist
2C:05:EF:8E:12:94:8C:93:85:F0:A2:FF:C7:AE:8D:49:DC:61:33:DE:78:BA:E7:6D:5B:28:8E:44:FD:A4:F3:8C
```

`apksigner verify --print-certs sigwrist.apk` shows the same SHA-256, in small letters without colons.

### On the watch

The list starts with your favourites and the chats you pinned in Signal, then come the most recent ones. Chats you muted in
Signal don't notify here either. Mentions and replies to you in a muted group do, unless you turned that off in Signal.

On the bridge's page you can override this for each chat: **Normal**, **Favourite**, or **Muted & Hidden**, which also takes it
off the list on the watch. **Overridden** marks these chats. That changes nothing in Signal, and **As in Signal** undoes it.

**Groups** notify once and are then quiet for five minutes, or until you read them. Mentions and replies to you always notify.
You can change this on the page.

**Write to somebody:** go up to **New message**, say a name, choose the person, speak.

**Photos** and stickers are shown in the colours the watch has, in black and white on the Pebble 2 Duo. Of videos you see
the preview picture. To look closer, double-tap a photo, or press Select and choose
**View photo**:

| | Button | Touch |
|---|---|---|
| Bigger, after three steps small again | Select | Tap the spot you want to see |
| Look around | Up and Down go through the photo column by column | Drag |
| Back to the chat | Back | Swipe right when the photo is small |

The watch feels only one finger, so there is no pinching.

**In a chat** one message is selected, at first the newest:

| Button | |
|---|---|
| Select | Reply menu: speak, type, quick replies, reply to this message, reactions. Press again to speak |
| Select, held | Speak a message to the chat right away |
| Up | Older messages |
| Down | Newer messages, after the newest back to the list of chats |

A chat shows up to 20 of its last messages (12 on the Pebble 2 Duo), fewer if they are very long. It moves by whole
screens, and a message that fits on one is always shown whole, in the same place. A longer one goes on over the next
screens, with three dots where it is cut. On a watch with a touchscreen you can also double-tap a
message for the reply menu, drag to turn to the next screen, and swipe right to go back. One tap only selects, as a tap also lights the
screen. In the reply menu, too, a double tap chooses.

Watches with a touchscreen have a keyboard (*Type* in the reply menu), with umlauts on the 123 page. Slide the finger to
correct a miss: a key counts when you let go. Back keeps what you have typed.

What you speak, type or pick is a new message in the chat, whichever message is selected. To answer one message in particular,
choose *Reply to this…* first. Others then see which one you mean. A small arrow in front of the name or time marks such
replies, and *Show original* in their reply menu shows the message they answer, however old it is. Back returns to the same
place in the chat.

A dot marks unread messages, in the list of chats and inside a chat. In an open chat the dots stay, so that you can see what
is new; they are gone the next time you open it. When you open the app, the list shows its dots as soon as the phone has
answered, so that nothing you read elsewhere looks unread. Your own messages have
a frame in another colour than those of others.

Bold, italic, struck out and monospace text is shown. Spoilers stay hidden.

Messages you have seen on the watch count as read on your phone too, and send a read receipt if you have those switched on in
Signal. If a message opened the app, that happens once you press a button or touch the screen.

To save the battery, the app closes by itself: 30 seconds after a message opened it, or after five minutes without a button
press.

**Colours, text size, vibration and left-handed mode:** in the Pebble app, open the settings of Sigwrist.

**Letters:** the watch only has Latin letters and most emoji. Cyrillic and Greek are spelled with Latin letters, and what can't
be shown becomes `[…]`.

### iPhone

Apple doesn't let a message open a watch app. Keep Signal's notifications: the Pebble app shows them on the watch. To answer,
open Sigwrist, where the new message is in front. Put it on a long press of a button (on the watch: Settings → Quick
Launch), then you need no menu. A Pebble plugin that comes with the watch app can also show notifications with replies, on
watchfaces that can show **Unread Signal messages**.

## Development

```
bridge/    Go server with the web page
watch/     watch app (C), its phone part and the plugin (JavaScript)
android/   Android app (Kotlin)
test/      a pretend signal-cli with invented people
```

```sh
(cd bridge && go vet . && go test -race .)   # SIGNAL_CLI=/path/to/signal-cli also tries the real one, without an account
node --test watch/test/*.test.js
```

To try everything without a Signal account, start the bridge with `SIGNAL_CLI=test/fake-signal-cli` (give the whole path) and
`ALLOWED_ACCOUNTS=+15550100`, and any `SETUP_PASSWORD` of 16 characters or more. Linking then works by itself.

`version` in `watch/package.json` counts for everything. The first Android build makes a signing key in `android/signing`. Keep
it: phones only accept updates signed with the same key.

### Releasing

GitHub tests and builds every change. To publish, raise `version` in `watch/package.json`, commit, wait until the build is
green, and push a tag with the same number:

```sh
git push origin main:refs/tags/v0.1.1
```

That makes the image, and a release with `sigwrist.apk` and `sigwrist.pbw`. Don't use `git push --tags`: a clone that
also follows Wristrix has its tags too, with the same names.

**Once, before the first release:**

- In the repository's settings, make an environment called `release` with two secrets: `ANDROID_KEYSTORE`
  (`base64 -w0 android/signing/release.p12`) and `ANDROID_KEYSTORE_PASSWORD` (the text in `android/signing/password`). GitHub's
  free plan only has environments in public repositories. Keep a backup of both files.
- After the release, check that the image `sigwrist` is public under *Packages*. Otherwise nobody
  else can download it.

**Update the bridge first,** then put the watch app in the store: a new watch app may need something that older bridges
don't have.

**[The Pebble appstore](https://apps.repebble.com/1d8486d1b02c4333a771f634)** gets the same `sigwrist.pbw` as the GitHub release. Never upload one that you got from a bridge: it
has the address of that bridge in it. Texts and pictures are in [store/](store/listing.md). After `pebble login`, in `watch/`:

```sh
gh release download v0.1.1 --repo marclawclaw/sigwrist --pattern sigwrist.pbw --dir ../dist --clobber

# The first time. This is public at once, even without --is-published.
pebble publish --non-interactive --pbw ../dist/sigwrist.pbw --category notifications \
  --source https://github.com/marclawclaw/sigwrist --release-notes "First version" \
  --description "$(sed '1,/^## Description/d' ../store/listing.md)" \
  --icon-small ../store/icon-80.png --icon-large ../store/icon-144.png --screenshots ../store/{emery,gabbro,flint}_?.png

# Later versions
pebble publish --non-interactive --is-published --pbw ../dist/sigwrist.pbw --release-notes "…"
```

Banners and the website go in at [developer.repebble.com/dashboard](https://developer.repebble.com/dashboard), which can also do
all of the above.

## Credits and licence

Sigwrist is a fork of [Wristrix](https://github.com/gymnae/wristrix) by gymnae, which does the same for Matrix. The watch
app, the Android app and much of the bridge come from there. Changed since December 2026: Signal instead of Matrix, with its own
message store, linking, sign-in, web page, name and icons.

Licence: [AGPL-3.0](LICENSE), like Wristrix. If you let others use a changed version over a network, you have to offer them its
source. signal-cli (GPL-3.0) runs as its own program. The keyboard is
[pebble-keyboard](https://github.com/TomBolger/pebble-keyboard) by Tom Bolger (Apache-2.0). All notices are in [NOTICE](NOTICE).
