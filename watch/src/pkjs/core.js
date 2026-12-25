// What the phone does for the watch: link it, fetch chats, send replies, pass on new messages.

var P = require('./protocol');

// The bridge puts its own address here when somebody downloads the app from it.
var BUILT_IN_SERVER = 'https://bridge.invalid';
var COLOURS = 11;

// Messages never cross the internet unencrypted: http is only for a bridge in the same home network. Also in plugin.js.
function secure(address) {
  var host = /^http:\/\/([^\/?#]*)/i.exec(address);
  if (!host) return address;
  host = host[1].toLowerCase();
  var name = host.replace(/:\d*$/, '');
  var home = host.indexOf('@') < 0 && (/^[a-z0-9-]+$/.test(name) || /\.(local|lan|internal|home\.arpa)$/.test(name) ||
    /^(127|10|192\.168|169\.254|172\.(1[6-9]|2\d|3[01]))(\.\d{1,3})+$/.test(name) || /^\[(::1|f[cd][0-9a-f:]+|fe80:[0-9a-f:]+)\]$/.test(name));
  return home ? address : 'https' + address.slice(4);
}

function Core(deps) {
  this.storage = deps.storage;
  this.request = deps.request;      // function(method, url, token, body, callback(status, json))
  this.openSocket = deps.openSocket; // function(url) -> WebSocket
  this.later = deps.later;          // setTimeout
  this.device = deps.device;        // name of the watch, for the list on the web page
  this.lang = deps.lang;
  this.messages = deps.messages;    // how many of a chat the watch has room for
  this.latin = deps.latin !== false;  // the watch has only Latin letters
  this.box = deps.box;              // the most room for a picture, and the colours for it
  this.queue = new P.MessageQueue(deps.send);
  this.sent = {};                   // what the watch already has, by slot
  var self = this;
  this.queue.dropped = function () { self.sent = {}; };
  this.current = null;              // chat open on the watch, null: the list
  this.stale = false;               // the list has changed while a chat was open
  this.socket = null;
  this.retry = 0;
  this.pairing = null;
  this.incoming = {};               // chat -> newest seq not yet reported as shown
}

Core.prototype.server = function () {
  return secure((this.storage.getItem('server') || BUILT_IN_SERVER).replace(/\/+$/, ''));
};

Core.prototype.token = function () { return this.storage.getItem('token') || ''; };

Core.prototype.api = function (method, path, body, callback) {
  if (method === 'GET' && this.latin) path += (path.indexOf('?') < 0 ? '?' : '&') + 'latin=1';
  this.request(method, this.server() + '/api/' + path, this.token(), body, callback);
};

// Sends something unless the watch has just that already. The radio is what costs the battery most.
Core.prototype.update = function (messages, slot) {
  var now = JSON.stringify(messages);
  if (this.sent[slot] === now) return;
  this.sent[slot] = now;
  this.queue.push(messages, slot);
};

Core.prototype.status = function (status, text) {
  this.update([{ Type: P.Type.STATUS, Flags: status, Lang: this.lang === 'de' ? 1 : 0, Text: text || '' }], 'status');
};

Core.prototype.host = function () { return this.server().replace(/^https?:\/\//, ''); };

// Anything but a good answer ends here. Returns true if the request failed.
Core.prototype.failed = function (code) {
  if (code === 200) return false;
  if (code === 401 || code === 403 || code === 409) this.current = null;  // the watch closes the chat
  if (code === 403) {
    this.storage.removeItem('token');
    this.pair();
  } else if (code === 401 || code === 409) {
    this.status(P.Status.SIGNED_OUT, this.host());
  } else {
    this.status(P.Status.OFFLINE, '');
  }
  return true;
};

// --- linking ---

Core.prototype.hasServer = function () { return this.server() !== 'https://bridge' + '.invalid'; };

Core.prototype.pair = function () {
  var self = this;
  if (self.pairing) return;
  if (!self.hasServer()) return self.status(P.Status.SIGNED_OUT, '');  // the settings ask for the address
  var pairing = self.pairing = { secret: '' };
  self.request('POST', self.server() + '/api/pair', '', { name: self.device }, function (code, res) {
    if (self.pairing !== pairing) return;  // another bridge was set meanwhile
    if (code !== 200) {
      self.pairing = null;
      self.status(P.Status.OFFLINE, '');
      return self.reopen();
    }
    self.pairing.secret = res.secret;
    self.pairing.code = res.code;
    self.sent = {};
    self.queue.push([{ Type: P.Type.PAIR, Lang: self.lang === 'de' ? 1 : 0, Text: res.code + '\x1f' + res.url }], 'status');
    self.pollPair();
  });
};

Core.prototype.pollPair = function () {
  var self = this, pairing = self.pairing;
  self.later(function () {
    if (self.pairing !== pairing) return;
    self.request('GET', self.server() + '/api/pair', pairing.secret, null, function (code, res) {
      if (self.pairing !== pairing) return;
      if (code === 200 && res.token) {
        self.pairing = null;
        self.storage.setItem('token', res.token);
        self.storage.removeItem('seq');
        self.open();
      } else if (code === 404) {  // the code has run out, show a new one
        self.pairing = null;
        self.pair();
      } else {
        self.pollPair();
      }
    });
  }, 2500);
};

// --- chats ---

// First thing after the app opens: the chat that wants attention and the list behind it.
Core.prototype.open = function () {
  var self = this;
  if (!self.token()) return self.pair();
  var reads = self.reads();
  for (var chat in reads) {  // the app was closed too early last time
    return self.read(Number(chat), reads[chat], function (ok) { if (ok) self.open(); else self.load(); });
  }
  self.load();
};

Core.prototype.load = function () {
  var self = this;
  self.api('GET', 'open', null, function (code, res) {
    if (self.failed(code)) {
      if (code !== 403) self.reopen();
      return;
    }
    self.reopens = 0;
    self.lang = res.lang;
    self.storage.setItem('lang', res.lang);  // for the plugin
    self.storage.setItem('latin', self.latin ? '1' : '');
    self.status(P.Status.OK);
    self.look();
    if (res.focus) self.showChat(res.focus, true);
    self.update(P.encodeChats(res.chats), 'chats');
    self.connect();
  });
};

// No connection or not signed in: keep looking, a little less often each time.
Core.prototype.reopen = function () {
  var self = this;
  if (self.reopening) return;
  self.reopens = Math.min((self.reopens || 0) + 1, 10);
  self.reopening = self.later(function () {
    self.reopening = null;
    self.open();
  }, 3000 * self.reopens);
};

// again: the watch shows this chat already, so it only needs changes
Core.prototype.showChat = function (chat, incoming, again) {
  this.current = chat.id;
  this.update(P.encodeOptions(P.Type.QUICK, chat.quick), 'quick');
  this.update(P.encodeOptions(P.Type.REACTIONS, chat.reactions), 'reactions');
  var messages = P.encodeChat(chat, incoming, this.messages, this.box);
  // That messages have been read is no reason to send them all again: their dots stay until something else changes
  var content = JSON.stringify([chat.id, chat.messages], function (key, value) { return key === 'unread' ? undefined : value; });
  if (again && this.sent.chat === content) return;
  this.sent.chat = content;
  this.queue.push(messages, 'chat');
};

Core.prototype.loadChat = function (id, incoming, again) {
  var self = this;
  self.api('GET', 'chats/' + id, null, function (code, res) {
    if (self.failed(code)) return;
    if (!incoming && self.current !== id) return;  // the wearer went on to another chat, or back to the list
    self.showChat(res, incoming, again);
  });
};

Core.prototype.loadChats = function () {
  var self = this;
  if (self.chatsTimer) return;
  self.chatsTimer = self.later(function () {
    self.chatsTimer = null;
    self.sendChats();
  }, 800);
};

// Nobody sees the list while a chat is open, and all that is sent keeps the radio busy for another ten seconds.
// So it waits until the wearer goes back to the list.
Core.prototype.sendChats = function () {
  var self = this;
  self.stale = self.current !== null;
  if (self.stale) return;
  self.api('GET', 'chats', null, function (code, res) {
    if (self.current !== null) self.stale = true;  // a chat was opened meanwhile
    else if (code === 200) self.update(P.encodeChats(res.chats), 'chats');
  });
};

// Sends something once, however often the network makes us try.
Core.prototype.deliver = function (chat, op, body) {
  var self = this, tries = 0, waits = 0;
  body.op = 'watch-' + op;
  (function attempt() {
    self.api('POST', 'chats/' + chat + '/send', body, function (code) {
      // The bridge is still at it, and each question waits a while. The watch gives up after 45 seconds.
      if (code === 504 && ++waits < 5) return self.later(attempt, 500);
      if (code !== 200 && code !== 504 && code !== 400 && code !== 403 && code !== 404 && ++tries < 4) {
        return self.later(attempt, 1000 * tries);
      }
      self.queue.push([{ Type: P.Type.SENT, Op: op, Flags: code === 200 ? 1 : 0 }]);
      if (code === 200) {
        if (self.current === chat) self.loadChat(chat, false, true);
      } else {
        self.failed(code === 200 || code === 400 || code === 404 ? 200 : code);
      }
    });
  })();
};

// --- live connection while the app is open ---

Core.prototype.connect = function () {
  var self = this;
  if (self.socket) return;
  var ws = self.socket = self.openSocket(self.server().replace(/^http/, 'ws') + '/api/ws');
  ws.onopen = function () {
    ws.send(JSON.stringify({ token: self.token(), after: self.seq === undefined ? -1 : self.seq }));
  };
  ws.onmessage = function (e) {
    self.onLive(JSON.parse(e.data));
  };
  ws.onclose = function (e) {
    if (self.socket !== ws) return;
    self.socket = null;
    if (e && e.code === 4403) return self.failed(403);
    if (e && e.code === 4401) return self.failed(401);
    self.retry = Math.min(self.retry + 1, 6);
    self.later(function () { self.connect(); }, 1000 * self.retry);
  };
};

Core.prototype.onLive = function (e) {
  this.retry = 0;
  if (e.type === 'hello') {
    if (this.seq === undefined) this.seq = e.seq;
  } else if (e.type === 'message') {
    if (e.message.seq) {
      this.seq = e.message.seq;
      this.incoming[e.message.chat] = e.message.seq;
    }
    this.loadChat(e.message.chat, true);
    this.loadChats();
  } else if (e.type === 'chat' || e.type === 'dismiss') {
    if (e.type === 'chat' && e.chat === this.current && !this.incoming[e.chat]) this.loadChat(e.chat, false, true);
    this.loadChats();
  }
};

// The message is on the screen, so the phone need not buzz for it.
Core.prototype.shown = function (chat) {
  var seq = this.incoming[chat];
  this.current = chat;
  delete this.incoming[chat];
  if (seq && this.socket && this.socket.readyState === 1) this.socket.send(JSON.stringify({ shown: seq }));
};

// --- what was read ---

// Kept until the bridge has it, because the Pebble app stops this script as soon as the watch app closes.
Core.prototype.reads = function () {
  try { return JSON.parse(this.storage.getItem('reads')) || {}; } catch (e) { return {}; }
};

Core.prototype.read = function (chat, msg, done) {
  var self = this, reads = self.reads();
  reads[chat] = msg;
  self.storage.setItem('reads', JSON.stringify(reads));
  self.api('POST', 'chats/' + chat + '/read', { msg: msg }, function (code) {
    var ok = code === 200 || code === 400 || code === 404;
    var left = self.reads();
    if (ok && left[chat] === msg) {
      delete left[chat];
      self.storage.setItem('reads', JSON.stringify(left));
    }
    done(ok);
  });
};

// --- pictures ---

Core.prototype.picture = function (chat, msg, size) {
  var self = this, w = size >> 16, h = size & 65535;
  self.api('GET', 'chats/' + chat + '/picture/' + msg + '?w=' + w + '&h=' + h + '&colors=' + self.box.colors, null, function (code, res) {
    self.queue.push(code === 200 ? P.encodePicture(msg, res.w, res.h, P.fromBase64(res.data)) : P.encodePicture(msg, 0, 0, []), 'picture');
  });
};

// The watch shows one photo as big as its screen. what: "W H x y w h", the size of the whole photo and the
// part in view. Empty when the wearer is done with it.
Core.prototype.photo = function (chat, msg, request, what) {
  var self = this, n = String(what || '').split(' ').map(Number);
  self.photoRequest = request;
  self.queue.push([], 'picture');  // whatever is left of the previous one is of no use
  if (n.length !== 6) return;
  self.api('GET', 'chats/' + chat + '/picture/' + msg + '?w=' + n[0] + '&h=' + n[1] + '&x=' + n[2] + '&y=' + n[3] + '&cw=' + n[4] + '&ch=' + n[5] +
    '&colors=' + self.box.colors, null, function (code, res) {
    if (self.photoRequest !== request) return;  // the wearer moved on
    var there = code === 200 && res.w === n[4] && res.h === n[5];  // bridges before 0.5.0 only know whole pictures
    self.queue.push(P.encodePhoto(request, there ? P.fromBase64(res.data) : []), 'picture');
  });
};

// --- what a message replies to ---

// The chat on the watch goes back only a few messages, so the bridge looks for it
Core.prototype.original = function (chat, msg) {
  var self = this, request = self.originalRequest = {};
  self.api('GET', 'chats/' + chat + '/original/' + msg, null, function (code, res) {
    if (self.originalRequest !== request) return;  // the wearer moved on
    if (code === 401 || code === 403 || code === 409) return self.failed(code);
    self.queue.push(P.encodeOriginal(msg, code === 200 ? res : null, code === 200 ? 0 : code === 404 ? 1 : 2), 'original');
  });
};

// --- requests from the watch ---

Core.prototype.onAppMessage = function (m) {
  switch (m.Type) {
    case P.Cmd.HELLO:
      this.current = null;
      this.sent = {};
      this.open();
      break;
    case P.Cmd.CHAT:
      this.current = m.Id;
      this.sent.status = null;  // it waits for an answer, also the same one again
      this.loadChat(m.Id, false);
      break;
    case P.Cmd.SEND:
      this.deliver(m.Id, m.Op, m.Msg ? { text: m.Text, msg: m.Msg, reply: true } : { text: m.Text });
      break;
    case P.Cmd.REACT:
      this.deliver(m.Id, m.Op, { react: m.Text, msg: m.Msg });
      break;
    case P.Cmd.READ:
      var self = this;
      this.read(m.Id, m.Msg || 0, function () { self.queue.push([{ Type: P.Type.READ }]); });
      break;
    case P.Cmd.PICTURE:
      this.picture(m.Id, m.Msg, m.Op);
      break;
    case P.Cmd.PHOTO:
      this.photo(m.Id, m.Msg, m.Op, m.Text);
      break;
    case P.Cmd.ORIGINAL:
      this.original(m.Id, m.Msg);
      break;
    case P.Cmd.FIND:
      this.find(m.Text);
      break;
    case P.Cmd.SHOWN:
      this.shown(m.Id);
      break;
    case P.Cmd.LIST:
      this.current = null;
      if (this.stale) this.sendChats();
      break;
  }
};

// Text size: 0 small, 1 medium, 2 large
Core.prototype.size = function () {
  var size = parseInt(this.storage.getItem('size'), 10);
  return size >= 0 && size <= 2 ? size : 1;
};

// Worn with the buttons on the left. Pebble.getActiveWatchInfo() does not tell.
Core.prototype.left = function () { return this.storage.getItem('left') === '1'; };

// The number of an accent colour, see look.c. The watch keeps its own from apps.
Core.prototype.colour = function () {
  var colour = parseInt(this.storage.getItem('colour'), 10);
  return colour >= 0 && colour < COLOURS ? colour : 0;
};

// Background: 0 light, 1 dark, 2 like the watch (only it knows, since PebbleOS 4.45; before that light)
Core.prototype.dark = function () {
  var dark = this.storage.getItem('dark');
  return dark === '1' ? 1 : dark === '0' ? 0 : 2;
};

// Vibrate when a message comes in. On unless turned off.
Core.prototype.vibe = function () { return this.storage.getItem('vibe') !== '0'; };

Core.prototype.look = function () {
  this.queue.push([{ Type: P.Type.LOOK, Flags: this.size() + (this.left() ? 4 : 0) + (this.dark() === 1 ? 8 : 0) + 16 * this.colour() + (this.dark() === 2 ? 256 : 0) + (this.vibe() ? 0 : 512) }], 'look');
};

Core.prototype.find = function (said) {
  var self = this;
  self.api('GET', 'find?q=' + encodeURIComponent(said), null, function (code, res) {
    var found = code === 200 ? P.encodeFound(res.found) : [{ Type: P.Type.FOUND, Flags: 1, Index: 0, Count: 0, Text: '' }];
    self.queue.push(found, 'found');
    if (code !== 200) self.failed(code);
  });
};

// --- settings page ---

// Answers with respond(), at once or later.
Core.prototype.onPageMessage = function (m, respond) {
  var self = this;
  self.queue.push([{ Type: P.Type.HOLD }], 'hold');  // without the watch app, the settings go nowhere
  if (m && m.type === 'session') {  // the bridge's page wants to know who wears this watch
    return self.api('POST', 'session', {}, function (code, res) { respond({ code: code === 200 ? res.code : '' }); });
  }
  if (m && m.type === 'server') {
    var server = String(m.server || '').trim().replace(/\/+$/, '');
    if (server && !/^https?:\/\//i.test(server)) server = 'https://' + server;
    server = secure(server);
    if (server !== this.server()) {
      this.storage.setItem('server', server);
      this.storage.removeItem('token');
      this.storage.removeItem('reads');
      this.pairing = null;
      if (this.socket) { var ws = this.socket; this.socket = null; ws.close(); }
      this.open();
    }
  }
  if (m && m.type === 'size') {
    this.storage.setItem('size', String(m.size));
    this.look();
  }
  if (m && m.type === 'left') {
    this.storage.setItem('left', m.left ? '1' : '');
    this.look();
  }
  if (m && m.type === 'colour') {
    this.storage.setItem('colour', String(m.colour));
    this.look();
  }
  if (m && m.type === 'dark') {
    this.storage.setItem('dark', m.dark === 2 ? '' : m.dark ? '1' : '0');
    this.look();
  }
  if (m && m.type === 'vibe') {
    this.storage.setItem('vibe', m.vibe ? '' : '0');
    this.look();
  }
  respond({ server: this.hasServer() ? this.server() : '', linked: !!this.token(), code: this.pairing && this.pairing.code || '',
    lang: this.lang, size: this.size(), left: this.left(),
    colours: this.box && this.box.colors > 2, colour: this.colour(), dark: this.dark(), vibe: this.vibe() });
};

module.exports = { Core: Core };
