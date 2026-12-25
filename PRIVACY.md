# Privacy

Signal Pebble has no central server. The people who make it receive nothing: no messages, no accounts, no statistics.

**The bridge** is a linked device of your Signal account. It decrypts your messages and stores them, so that the watch can show
them. Whoever runs it can read them and could write as you. Only use a bridge run by yourself or by somebody you trust.

**What it stores:** new messages for 30 days (`KEEP_DAYS`), the names of your contacts and groups, pictures, the keys of the
linked device, your settings and your connected watches. Messages and Signal keys are not encrypted on its disk, so encrypt
the disk if others can get at it, and keep backups safe. signal-cli also keeps what you send for about a day, to send it again if
somebody's phone couldn't read it. Disappearing messages are deleted when their time is up. View-once pictures are not stored.
Previews and other files that signal-cli downloads but the watch doesn't need are deleted within about 15 minutes.

**The watch and the phone** keep the address of your bridge, a key to sign in there, your settings, and on the watch the names
and last messages of your recent chats. A disappearing message can stay in that list until the watch next reaches the bridge.

**On the way** between your phone and the bridge, everything is encrypted (https). Only a bridge in your own home network may be
reached without it.

**Others involved:**
- Signal's servers pass on your messages, encrypted, as with every linked device.
- What you speak is turned into text by the speech recognition set up in the Pebble app.
- The Pebble app on your phone passes everything between the watch and the bridge.
- If you switch on notifications on the bridge's web page, they travel encrypted through the push service of your browser.

**Deleting:** tap **Unlink and delete everything** on the bridge's page, then remove *Signal Pebble* in Signal under Linked
devices. If you only remove it there, the bridge deletes your messages within about ten minutes, but keeps your number and
settings for the next time. Removing the app from the watch removes what is stored there.
