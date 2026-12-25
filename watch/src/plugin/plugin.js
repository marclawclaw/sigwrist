// Runs in the Pebble app while a watchface shows the unread count. New messages become
// notifications that can be answered on the spot. This is the way to reply on an iPhone.
// A plugin starts afresh for every request, so everything it knows is in localStorage.

var BUILT_IN_SERVER = 'https://bridge.invalid';

// The Pebble app ends a request after 20 seconds and runs only one at a time. So wait for news,
// but not so long that a reply has to queue, and not at all just after a message came in.
var WAIT = 10;
var REPLY_LIKELY_MS = 60000;

var TEXT = {
  en: { reply: 'Reply', sent: 'Sent', failed: 'Not sent', waiting: 'Still sending. Check the chat before you try again.', unread: 'Signal' },
  de: { reply: 'Antworten', sent: 'Gesendet', failed: 'Nicht gesendet', waiting: 'Sendet noch. Sieh im Chat nach, bevor du es noch einmal versuchst.', unread: 'Signal' }
};

// The same as in core.js: http only in the same home network
function secure(address) {
  var host = /^http:\/\/([^\/?#]*)/i.exec(address);
  if (!host) return address;
  host = host[1].toLowerCase();
  var name = host.replace(/:\d*$/, '');
  var home = host.indexOf('@') < 0 && (/^[a-z0-9-]+$/.test(name) || /\.(local|lan|internal|home\.arpa)$/.test(name) ||
    /^(127|10|192\.168|169\.254|172\.(1[6-9]|2\d|3[01]))(\.\d{1,3})+$/.test(name) || /^\[(::1|f[cd][0-9a-f:]+|fe80:[0-9a-f:]+)\]$/.test(name));
  return home ? address : 'https' + address.slice(4);
}

function api(method, path, body) {
  var server = secure((localStorage.getItem('server') || BUILT_IN_SERVER).replace(/\/+$/, ''));
  var options = { method: method, headers: { Authorization: 'Bearer ' + localStorage.getItem('token') } };
  if (body) {
    options.headers['Content-Type'] = 'application/json';
    options.body = JSON.stringify(body);
  }
  return fetch(server + '/api/' + path, options).then(function (res) {
    if (!res.ok) throw new Error('HTTP ' + res.status);
    return res.json();
  });
}

function text() { return TEXT[localStorage.getItem('lang')] || TEXT.en; }

function notificationFor(m) {
  var actions = [{
    title: text().reply, type: 'pluginAction', action: 'reply', args: { chat: String(m.chat) },
    inputArg: 'text', replies: m.quick
  }];
  m.reactions.slice(0, 3).forEach(function (emoji) {
    actions.push({ title: emoji, type: 'pluginAction', action: 'react', args: { chat: String(m.chat), msg: String(m.msg), emoji: emoji } });
  });
  return {
    layout: {
      type: 'commNotification',
      title: m.dm || m.chat_name === m.sender ? m.sender : m.sender + ' · ' + m.chat_name,
      sender: m.sender,
      body: m.text,
      tinyIcon: 'system://images/GENERIC_SMS',
      backgroundColor: '#00AA55'
    },
    actions: actions
  };
}

function unreadData(count) {
  return {
    validUntilMs: Date.now() + 5 * 60000,
    instances: [{ instanceId: 'unread', properties: {
      name: { shortText: { text: text().unread } },
      unread: { shortText: { text: String(count) }, numericValue: { value: count, unit: '' } }
    } }]
  };
}

async function onSource(request, respond) {
  if (!localStorage.getItem('token')) return respond.error('AUTH_REQUIRED', 'Open Signal Pebble on the watch first.');
  var after = localStorage.getItem('seq');
  var lately = Date.now() - Number(localStorage.getItem('notified') || 0) < REPLY_LIKELY_MS;
  var res;
  try {
    res = await api('GET', 'inbox?after=' + (after === null ? -1 : after) + '&wait=' + (request.first || lately ? 0 : WAIT) +
      (localStorage.getItem('latin') === '' ? '' : '&latin=1'));
  } catch (e) {
    return respond.error('PLUGIN_UNAVAILABLE', e.message);
  }
  res.messages.forEach(function (m) {
    if (m.quiet) return;
    Pebble.showNotification(notificationFor(m));
    localStorage.setItem('notified', String(Date.now()));
  });
  // Only now: if the app is stopped before this point, the message comes again instead of getting lost.
  localStorage.setItem('seq', String(res.seq));
  respond.data(unreadData(res.unread));
}

async function onAction(request, respond) {
  var a = request.args || {};
  var body = { op: 'plugin-' + Date.now() + '-' + Math.floor(Math.random() * 1e9) };
  if (request.action === 'reply') body.text = a.text;
  else if (request.action === 'react') { body.react = a.emoji; body.msg = Number(a.msg); }
  else return respond.error('INVALID_REQUEST');
  // Trying again under the same number asks how it went, it doesn't send twice
  for (var attempt = 0; ; attempt++) {
    try {
      await api('POST', 'chats/' + encodeURIComponent(a.chat) + '/send', body);
      return respond.ok({ text: text().sent, refreshed: ['messages/signal'] });
    } catch (e) {
      var waiting = e.message === 'HTTP 504';
      if (attempt >= (waiting ? 3 : 1)) return respond.error('UNKNOWN', waiting ? text().waiting : text().failed);
    }
  }
}

Pebble.registerSourceHandler(onSource);
Pebble.registerActionHandler(onAction);
