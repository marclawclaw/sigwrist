// node --test watch/test
const test = require('node:test');
const assert = require('node:assert');
const P = require('../src/pkjs/protocol');
const { Core } = require('../src/pkjs/core');

const tick = () => new Promise(r => setImmediate(r));

function setup(routes, stored) {
  const data = Object.assign({ server: 'https://pebble.test' }, stored);
  const t = { sent: [], requests: [], sockets: [], timers: [], data };
  t.core = new Core({
    storage: { getItem: k => (k in data ? data[k] : null), setItem: (k, v) => { data[k] = v; }, removeItem: k => { delete data[k]; } },
    request(method, url, token, body, cb) {
      const key = method + ' ' + url.replace('https://pebble.test/api/', '');
      t.requests.push({ key, token, body: body && Object.assign({}, body) });
      const r = key in routes ? routes[key] : routes[key.replace(/[?&]latin=1$/, '')];
      const res = typeof r === 'function' ? r(body) : r;
      setImmediate(() => cb(...(res || [404, {}])));
    },
    openSocket(url) { const ws = { url, out: [], readyState: 1, send(x) { this.out.push(JSON.parse(x)); }, close() {} }; t.sockets.push(ws); return ws; },
    later(f, ms) { t.timers.push({ f, ms }); return t.timers.length; },
    device: 'Pebble Time 2', lang: 'en', box: { w: 160, h: 150, colors: 16 },
    send(dict, ack) { t.sent.push(dict); setImmediate(ack); }
  });
  t.settle = async () => { for (let i = 0; i < 60; i++) await tick(); };
  t.page = m => { let answer; t.core.onPageMessage(m, r => { answer = r; }); return answer; };
  t.types = () => t.sent.map(m => m.Type);
  t.runTimers = () => { const all = t.timers.splice(0); all.forEach(x => x.f()); };
  return t;
}

const chat = { id: 7, name: 'Ben', dm: true, quick: ['OK'], reactions: ['👍'],
  messages: [{ id: 3, own: false, sender: 'Ben', text: 'Hi\x1e\x1f!', at: 5000 }] };

test('shows a code, then opens once the code was entered', async () => {
  let linked = false;
  const t = setup({
    'POST pair': [200, { code: '123456', secret: 's', url: 'pebble.example.org' }],
    'GET pair': () => [200, { token: linked ? 'tok' : '' }],
    'GET open': [200, { lang: 'de', focus: null, chats: [] }]
  });
  t.core.open();
  await t.settle();
  assert.equal(t.sent[0].Type, P.Type.PAIR);
  assert.equal(t.sent[0].Text, '123456\x1fpebble.example.org');
  t.runTimers(); await t.settle();
  assert.equal(t.data.token, undefined);
  linked = true;
  t.runTimers(); await t.settle();
  assert.equal(t.data.token, 'tok');
  assert.deepEqual(t.types().slice(1), [P.Type.STATUS, P.Type.LOOK, P.Type.CHATS]);
  assert.equal(t.sent[1].Lang, 1);
});

test('puts the new message in front and reports it as shown', async () => {
  const t = setup({ 'GET open': [200, { lang: 'en', focus: chat, chats: [] }], 'GET chats/7': [200, chat], 'GET chats': [200, { chats: [] }] }, { token: 'tok' });
  t.core.open();
  await t.settle();
  assert.deepEqual(t.types(), [P.Type.STATUS, P.Type.LOOK, P.Type.QUICK, P.Type.REACTIONS, P.Type.CHAT, P.Type.MESSAGES, P.Type.CHATS]);
  assert.equal(t.sent[4].Flags, P.Flag.DM | P.Flag.INCOMING);
  assert.equal(t.sent[5].Text, '3\x1f0\x1f5\x1fBen\x1fHi!\x1f\x1f0\x1f0\x1e');
  const ws = t.sockets[0];
  assert.equal(ws.url, 'wss://pebble.test/api/ws');
  ws.onopen();
  assert.deepEqual(ws.out[0], { token: 'tok', after: -1 });
  t.core.onLive({ type: 'hello', seq: 4 });
  t.core.onLive({ type: 'message', chat: 7, message: { chat: 7, seq: 5 } });
  await t.settle();
  t.core.onAppMessage({ Type: P.Cmd.SHOWN, Id: 7 });
  assert.deepEqual(ws.out[1], { shown: 5 });
  // After a lost connection it asks for what came after the last message
  ws.onclose({ code: 1006 });
  t.runTimers();
  t.sockets[1].onopen();
  assert.deepEqual(t.sockets[1].out[0], { token: 'tok', after: 5 });
});

test('sends a reply again under the same number until it arrives', async () => {
  let n = 0;
  const t = setup({ 'POST chats/7/send': () => (++n < 3 ? [0, {}] : [200, { ok: true }]) }, { token: 'tok' });
  t.core.onAppMessage({ Type: P.Cmd.SEND, Id: 7, Op: 42, Text: 'Yes' });
  await t.settle(); t.runTimers(); await t.settle(); t.runTimers(); await t.settle();
  assert.deepEqual(t.requests.map(r => r.body.op), ['watch-42', 'watch-42', 'watch-42']);
  assert.deepEqual(t.sent, [{ Type: P.Type.SENT, Op: 42, Flags: 1 }]);
});

test('keeps asking while the bridge is still sending', async () => {
  let n = 0;
  const t = setup({ 'POST chats/7/send': () => (++n < 5 ? [504, { error: 'pending' }] : [200, { ok: true }]) }, { token: 'tok' });
  t.core.onAppMessage({ Type: P.Cmd.SEND, Id: 7, Op: 42, Text: 'Yes' });
  for (let i = 0; i < 5; i++) { await t.settle(); t.runTimers(); }
  await t.settle();
  assert.equal(n, 5);
  assert.deepEqual(t.sent[0], { Type: P.Type.SENT, Op: 42, Flags: 1 });
});

test('says so when a reply cannot be sent', async () => {
  const t = setup({ 'POST chats/7/send': [400, { error: 'send_failed' }] }, { token: 'tok' });
  t.core.onAppMessage({ Type: P.Cmd.SEND, Id: 7, Op: 1, Text: 'Yes' });
  await t.settle();
  assert.deepEqual(t.sent, [{ Type: P.Type.SENT, Op: 1, Flags: 0 }]);
});

test('links again after the watch was removed on the web page', async () => {
  const t = setup({ 'GET open': [403, {}], 'POST pair': [200, { code: '111222', secret: 's', url: 'x' }] }, { token: 'old' });
  t.core.open();
  await t.settle();
  assert.equal(t.data.token, undefined);
  assert.equal(t.sent.at(-1).Type, P.Type.PAIR);
});

test('retries by itself without a connection', async () => {
  let online = false;
  const t = setup({ 'GET open': () => (online ? [200, { lang: 'en', chats: [] }] : [0, {}]) }, { token: 'tok' });
  t.core.open();
  await t.settle();
  assert.equal(t.sent[0].Flags, P.Status.OFFLINE);
  online = true;
  t.runTimers(); await t.settle();
  assert.equal(t.sent[1].Flags, P.Status.OK);
});

test('long texts are cut at characters and split into small messages', () => {
  const many = Object.assign({}, chat, { messages: Array.from({ length: 30 }, (_, i) => ({ id: i, sender: 'Ä'.repeat(40), text: '😊'.repeat(400), at: 0 })) });
  const out = P.encodeChat(many, false);
  for (const m of out) assert.ok(P.utf8Length(m.Text) <= P.CHUNK_BYTES);
  const records = out.slice(1).flatMap(m => m.Text.split('\x1e').filter(Boolean));
  assert.equal(records.length, 11);  // 7000 bytes
  assert.equal(records.at(-1).split('\x1f')[0], '29');
  assert.ok(P.utf8Length(records[0].split('\x1f')[4]) < 600);
  assert.ok(!records[0].includes('�'));
});

test('passes on formatting, and only its marks', () => {
  const of = (m, box) => P.encodeChat(Object.assign({}, chat, { messages: [Object.assign({ id: 1, sender: 'B', at: 0 }, m)] }), false, 20, box)[1].Text.split('\x1f')[4];
  const box = { w: 100, h: 100 };
  assert.equal(of({ text: 'a b', rich: '\x01a\x01 \x1eb\x1f' }), '\x01a\x01 b');
  assert.equal(of({ text: '\x01a' }), 'a');
  assert.equal(of({ text: 'a b', rich: 'a \x03b', reactions: '👍' }), 'a \x03b');  // reactions have a field of their own
  assert.equal(P.encodeChat(Object.assign({}, chat, { messages: [{ id: 1, sender: 'B', at: 0, text: 'a', reactions: '👍❤️' }] }), false)[1].Text.split('\x1f')[5],
    '👍❤');  // without the variation selector, which the watch lacks
  assert.equal(of({ text: 'Photo: a', rich: '\x01a', picture: { w: 9, h: 9, caption: 'a' } }, box), '\x01a');
  assert.equal(of({ text: 'Photo: a', rich: '\x01a', picture: { w: 9, h: 9, caption: 'a' } }), 'Photo: a');
});

test('finds people, answers one message and passes on the text size', async () => {
  const t = setup({
    'GET find?q=Clara%20S&latin=1': [200, { found: [{ id: 9, name: 'Clara', detail: 'New chat · @clara:x' }] }],
    'GET find?q=Ben&latin=1': [0, {}],
    'POST chats/7/send': [200, { ok: true }]
  }, { token: 'tok' });
  t.core.onAppMessage({ Type: P.Cmd.FIND, Text: 'Clara S' });
  await t.settle();
  assert.deepEqual(t.sent, [{ Type: P.Type.FOUND, Index: 0, Count: 1, Text: '9\x1fClara\x1fNew chat · @clara:x\x1e' }]);
  t.core.onAppMessage({ Type: P.Cmd.FIND, Text: 'Ben' });
  await t.settle();
  assert.equal(t.sent[1].Flags, 1);
  t.core.onAppMessage({ Type: P.Cmd.SEND, Id: 7, Op: 3, Msg: 12, Text: 'Yes' });
  t.core.onAppMessage({ Type: P.Cmd.SEND, Id: 7, Op: 4, Msg: 0, Text: 'No' });
  await t.settle();
  assert.deepEqual(t.requests.slice(2).map(r => r.body), [{ text: 'Yes', msg: 12, reply: true, op: 'watch-3' }, { text: 'No', op: 'watch-4' }]);
  assert.equal(t.page({ type: 'get' }).size, 1);
  assert.equal(t.page({ type: 'size', size: 2 }).size, 2);
  await t.settle();
  assert.deepEqual(t.sent.at(-1), { Type: P.Type.LOOK, Flags: 2 + 256 });
  assert.equal(t.page({ type: 'left', left: true }).left, true);
  await t.settle();
  assert.deepEqual(t.sent.at(-1), { Type: P.Type.LOOK, Flags: 6 + 256 });
  assert.equal(t.page({ type: 'colour', colour: 6 }).colour, 6);
  assert.equal(t.page({ type: 'dark', dark: 1 }).dark, 1);
  await t.settle();
  assert.deepEqual(t.sent.at(-1), { Type: P.Type.LOOK, Flags: 6 + 8 + 6 * 16 });
  assert.equal(t.page({ type: 'dark', dark: 0 }).dark, 0);
  await t.settle();
  assert.deepEqual(t.sent.at(-1), { Type: P.Type.LOOK, Flags: 6 + 6 * 16 });
  assert.equal(t.page({ type: 'dark', dark: 2 }).dark, 2);
  await t.settle();
  assert.deepEqual(t.sent.at(-1), { Type: P.Type.LOOK, Flags: 6 + 6 * 16 + 256 });
  assert.equal(t.page({ type: 'get' }).vibe, true);
  assert.equal(t.page({ type: 'vibe', vibe: false }).vibe, false);
  await t.settle();
  assert.deepEqual(t.sent.at(-1), { Type: P.Type.LOOK, Flags: 6 + 6 * 16 + 256 + 512 });
});

test('marks favourites and leaves out what does not fit on a small watch', () => {
  const text = P.encodeChats([{ id: 1, fav: true, unread: 1, at: 0, name: 'A', preview: '' }])[0].Text;
  assert.equal(text.split('\x1f')[1], String(P.Flag.FAVOURITE | P.Flag.UNREAD));
  const many = Object.assign({}, chat, { messages: Array.from({ length: 20 }, (_, i) => ({ id: i, sender: 'B', text: 'x', at: 0 })) });
  assert.equal(P.encodeChat(many, false, 12)[1].Count, 12);
  assert.equal(P.encodeChat(many, false)[1].Count, 20);
  const long = Object.assign({}, chat, { messages: many.messages.map(m => Object.assign({}, m, { text: 'x'.repeat(700) })) });
  const sent = P.encodeChat(long, false, 12).slice(1);
  assert.equal(sent[0].Count, 7);  // 4400 bytes, 601 for each with its reactions
  assert.ok(sent.at(-1).Text.startsWith('19\x1f'));
});

test('remembers what was read until the bridge knows', async () => {
  let online = false;
  const t = setup({ 'POST chats/7/read': () => (online ? [200, { ok: true }] : [0, {}]), 'GET open': [200, { lang: 'en', chats: [] }] }, { token: 'tok' });
  t.core.onAppMessage({ Type: P.Cmd.READ, Id: 7, Msg: 3 });
  await t.settle();
  assert.deepEqual(t.sent, [{ Type: P.Type.READ }]);
  assert.deepEqual(JSON.parse(t.data.reads), { 7: 3 });
  online = true;
  t.core.open();
  await t.settle();
  assert.deepEqual(t.requests.slice(1).map(r => r.key), ['POST chats/7/read', 'GET open?latin=1']);
  assert.deepEqual(t.requests[1].body, { msg: 3 });
  assert.deepEqual(JSON.parse(t.data.reads), {});
});

test('shows a chat without vibrating if the bridge says so', async () => {
  const t = setup({ 'GET open': [200, { lang: 'en', focus: Object.assign({ quiet: true }, chat), chats: [] }] }, { token: 'tok' });
  t.core.open();
  await t.settle();
  assert.equal(t.sent.find(m => m.Type === P.Type.CHAT).Flags, P.Flag.DM | P.Flag.INCOMING | P.Flag.QUIET);
});

test('sends only what changed', async () => {
  let now = Object.assign({}, chat, { unread: true, messages: [Object.assign({}, chat.messages[0], { unread: true })] });
  const t = setup({ 'GET open': [200, { lang: 'en', focus: now, chats: [] }], 'GET chats/7': () => [200, now], 'GET chats': [200, { chats: [] }] }, { token: 'tok' });
  t.core.open();
  await t.settle();
  assert.equal(t.sent.find(m => m.Type === P.Type.MESSAGES).Text.split('\x1f')[1], String(P.Flag.UNREAD));
  const before = t.sent.length;
  t.core.onLive({ type: 'chat', chat: 7 });
  await t.settle(); t.runTimers(); await t.settle();
  assert.equal(t.sent.length, before);
  now = Object.assign({}, chat, { unread: false, messages: [Object.assign({}, chat.messages[0], { unread: false })] });  // read meanwhile
  t.core.onLive({ type: 'chat', chat: 7 });
  await t.settle(); t.runTimers(); await t.settle();
  assert.equal(t.sent.length, before);
  t.core.onAppMessage({ Type: P.Cmd.CHAT, Id: 7 });  // opened by hand: the watch has nothing of it any more
  await t.settle();
  assert.deepEqual(t.types().slice(before), [P.Type.CHAT, P.Type.MESSAGES]);
});

test('the list of chats waits while a chat is open', async () => {
  let preview = 'a';
  const list = () => [{ id: 7, name: 'Ben', at: 0, preview }, { id: 8, name: 'Clara', at: 0, preview }];
  const t = setup({ 'GET open': () => [200, { lang: 'en', focus: chat, chats: list() }], 'GET chats/7': [200, chat], 'GET chats': () => [200, { chats: list() }] }, { token: 'tok' });
  t.core.open();
  await t.settle();
  const before = t.sent.length;
  const live = async (e) => { t.core.onLive(e); await t.settle(); t.runTimers(); await t.settle(); };
  preview = 'b';
  await live({ type: 'chat', chat: 8 });
  await live({ type: 'dismiss', chat: 8 });
  assert.equal(t.sent.length, before);
  t.core.onAppMessage({ Type: P.Cmd.LIST });
  await t.settle();
  assert.deepEqual(t.types().slice(before), [P.Type.CHATS]);
  assert.ok(t.sent.at(-1).Text.includes('\x1fb\x1e'));
  // On the list, news come at once
  preview = 'c';
  await live({ type: 'chat', chat: 8 });
  assert.equal(t.sent.length, before + 2);
  // Nothing has changed: nothing is asked for or sent
  t.core.onAppMessage({ Type: P.Cmd.CHAT, Id: 7 });
  await t.settle();
  const asked = t.requests.length, sent = t.sent.length;
  t.core.onAppMessage({ Type: P.Cmd.LIST });
  await t.settle();
  assert.deepEqual([t.requests.length, t.sent.length], [asked, sent]);
});

test('a chat that comes too late does not open again behind the list', async () => {
  const t = setup({ 'GET chats/7': [200, chat] }, { token: 'tok' });
  t.core.onAppMessage({ Type: P.Cmd.CHAT, Id: 7 });
  t.core.onAppMessage({ Type: P.Cmd.LIST });
  await t.settle();
  assert.equal(t.sent.length, 0);
  assert.equal(t.core.current, null);
});

test('passes on pictures in pieces, after everything else', async () => {
  const bytes = Buffer.from(Array.from({ length: 2500 }, (_, i) => i % 256));
  const photo = Object.assign({}, chat, { messages: [{ id: 3, sender: 'Ben', text: 'Photo: Look', at: 0, picture: { w: 1200, h: 900, caption: 'Look' } }] });
  const t = setup({ 'GET chats/7/picture/3?w=160&h=120&colors=16&latin=1': [200, { w: 160, h: 120, data: bytes.toString('base64') }], 'GET chats/7': [200, photo] }, { token: 'tok' });
  t.core.onAppMessage({ Type: P.Cmd.CHAT, Id: 7 });
  await t.settle();
  assert.equal(t.sent.at(-1).Text, '3\x1f0\x1f0\x1fBen\x1fLook\x1f\x1f160\x1f120\x1e');
  t.sent.length = 0;
  t.core.onAppMessage({ Type: P.Cmd.PICTURE, Id: 7, Msg: 3, Op: 160 * 65536 + 120 });
  await t.settle();
  assert.deepEqual(t.sent.map(m => [m.Index, m.Count, m.Data.length]), [[0, 2500, 1100], [1100, 2500, 1100], [2200, 2500, 300]]);
  assert.deepEqual(t.sent.flatMap(m => m.Data), [...bytes]);
  t.sent.length = 0;
  t.core.onAppMessage({ Type: P.Cmd.PICTURE, Id: 7, Msg: 4, Op: 160 * 65536 + 120 });
  await t.settle();
  assert.deepEqual(t.sent, [{ Type: P.Type.PICTURE, Id: 4, Index: 0, Count: 0, Op: 0 }]);

  const order = [], acks = [];
  const q = new P.MessageQueue((m, ack) => { order.push(m.n); acks.push(ack); });
  q.push([{ n: 'p1' }, { n: 'p2' }, { n: 'p3' }], 'picture');
  q.push([{ n: 'a1' }, { n: 'a2' }], 'chat');
  while (acks.length) acks.shift()();
  assert.deepEqual(order, ['p1', 'a1', 'a2', 'p2', 'p3']);
});

test('the settings page gets what it needs to connect the watch', async () => {
  const t = setup({ 'POST pair': [200, { code: '123456', secret: 's', url: 'x' }], 'POST session': [200, { code: 'once' }] });
  assert.equal(t.page({ type: 'get' }).code, '');
  t.core.open();
  await t.settle();
  assert.equal(t.page({ type: 'get' }).code, '123456');
  assert.equal(t.page({ type: 'get' }).linked, false);
  t.data.token = 'tok';
  let answer;
  t.core.onPageMessage({ type: 'session' }, r => { answer = r; });
  await t.settle();
  assert.deepEqual(answer, { code: 'once' });
  assert.equal(t.types().at(-1), P.Type.HOLD);
});

test('without an address the watch points to the settings', async () => {
  const t = setup({ 'POST pair': [200, { code: '123456', secret: 's', url: 'x' }] }, { server: '' });
  t.core.open();
  await t.settle();
  assert.deepEqual(t.sent, [{ Type: P.Type.STATUS, Flags: P.Status.SIGNED_OUT, Lang: 0, Text: '' }]);
  assert.equal(t.page({ type: 'get' }).server, '');
  assert.equal(t.page({ type: 'server', server: 'pebble.test/' }).server, 'https://pebble.test');
  await t.settle();
  assert.equal(t.sent.at(-1).Type, P.Type.PAIR);
});

test('messages never go through the internet unencrypted', async () => {
  const t = setup({}, { server: 'http://pebble.example.org:8080/' });
  assert.equal(t.core.server(), 'https://pebble.example.org:8080');  // stored by an older version
  const enter = server => t.page({ type: 'server', server }).server;
  for (const [typed, used] of [['http://pebble.example.org', 'https://pebble.example.org'], ['HTTP://Pebble.example.org/', 'https://Pebble.example.org'],
    ['http://10.example.org', 'https://10.example.org'], ['http://8.8.8.8:8080', 'https://8.8.8.8:8080'], ['http://172.32.0.1', 'https://172.32.0.1'],
    ['http://localhost:1@example.org', 'https://localhost:1@example.org'], ['http://fd.example.org', 'https://fd.example.org'], ['http://[2001:db8::1]', 'https://[2001:db8::1]']]) {
    assert.equal(enter(typed), used);
  }
  for (const home of ['http://demo:8080', 'http://localhost', 'http://192.168.1.5:8080', 'http://10.0.0.2', 'http://172.16.0.9', 'http://nas.local:8080', 'http://[fd00::2]:8080']) {
    assert.equal(enter(home), home);
  }
  await t.settle();
});

test('sends the part of a photo that is in view, and only the last one asked for', async () => {
  const route = (x) => 'GET chats/7/picture/3?w=520&h=390&x=' + x + '&y=10&cw=260&ch=250&colors=16&latin=1';
  const bytes = Buffer.alloc(2500, 7), part = [200, { w: 260, h: 250, data: bytes.toString('base64') }];
  const t = setup({ [route(0)]: part, [route(50)]: part, [route(90)]: [200, { w: 200, h: 150, data: 'AAAA' }] }, { token: 'tok' });
  const ask = (op, x) => t.core.onAppMessage({ Type: P.Cmd.PHOTO, Id: 7, Msg: 3, Op: op, Text: x === undefined ? '' : `520 390 ${x} 10 260 250` });
  ask(1, 0); ask(2, 50);
  await t.settle();
  assert.deepEqual(t.sent.map(m => [m.Type, m.Op, m.Index, m.Count, m.Data.length]), [[14, 2, 0, 2500, 1100], [14, 2, 1100, 2500, 1100], [14, 2, 2200, 2500, 300]]);
  t.sent.length = 0;
  ask(3, 90);  // an older bridge
  await t.settle();
  assert.deepEqual(t.sent, [{ Type: P.Type.PHOTO, Op: 3, Index: 0, Count: 0 }]);
  t.sent.length = 0;
  ask(4, 0); ask(0);  // closed at once
  await t.settle();
  assert.deepEqual(t.sent, []);
});

test('marks replies and fetches what they reply to', async () => {
  let answer = [200, { id: 2, own: true, sender: 'Anna', text: 'Photo: Lake', at: 4000, picture: { w: 10, h: 10, caption: 'Lake' } }];
  const t = setup({ 'GET chats/7/original/3': () => answer, 'GET chats/7/original/4': [404, {}], 'GET chats/7/original/5': [502, {}] }, { token: 'tok' });
  const marked = P.encodeChat(Object.assign({}, chat, { messages: [{ id: 3, sender: 'Ben', text: 'Yes', at: 0, reply: true, unread: true }] }), false);
  assert.equal(marked[1].Text.split('\x1f')[1], String(P.Flag.REPLY | P.Flag.UNREAD));

  t.core.onAppMessage({ Type: P.Cmd.ORIGINAL, Id: 7, Msg: 3 });
  await t.settle();
  assert.deepEqual(t.sent, [{ Type: P.Type.ORIGINAL, Id: 3, Flags: 0, Text: '2\x1f2\x1f4\x1fAnna\x1fPhoto: Lake\x1f\x1f0\x1f0\x1e' }]);
  t.core.onAppMessage({ Type: P.Cmd.ORIGINAL, Id: 7, Msg: 4 });
  await t.settle();
  t.core.onAppMessage({ Type: P.Cmd.ORIGINAL, Id: 7, Msg: 5 });
  await t.settle();
  assert.deepEqual(t.sent.slice(1).map(m => [m.Id, m.Flags, m.Text]), [[4, 1, ''], [5, 2, '']]);

  t.core.onAppMessage({ Type: P.Cmd.ORIGINAL, Id: 7, Msg: 3 });  // the answer comes after the next question
  t.core.onAppMessage({ Type: P.Cmd.ORIGINAL, Id: 7, Msg: 4 });
  await t.settle();
  assert.deepEqual(t.sent.slice(3).map(m => m.Id), [4]);
});
