'use strict';

const TEXT = {
	en: {
		password: 'Setup password of this bridge', password_text: 'Whoever runs the bridge has it: SETUP_PASSWORD in its settings.',
		link_title: 'Link your Signal account', link_text: 'The bridge becomes a linked device of your account, like Signal on a computer.', link_start: 'Show the code',
		link_step1: 'On your phone, open Signal and go to Settings → Linked devices.', link_step2: 'Tap “Link new device” and scan this code.', link_step3: 'If Signal offers to transfer your messages, choose not to.',
		link_wait: 'Waiting for your phone. The code works for three minutes.', link_screen: 'You need a second screen, as your phone has to scan the code.',
		again_title: 'Already linked?', again_text: 'Get a code in your own “Note to Self” chat in Signal.', number: 'Your phone number, with country code', send_code: 'Send me a code',
		code_sent: 'If this number is linked here, a code is now in your Note to Self.', signin_code: 'Code from Note to Self', sign_in: 'Sign in',
		watch: 'Watch', watch_text: 'Open Sigwrist on the watch and enter the six digits it shows.', watch_get: 'Install the watch app', watch_code: 'Digits on the watch', watch_connect: 'Connect',
		watch_connected: 'Your watch is connected.', in_app: 'Connecting your watch…', test: 'Send a test message', test_sent: 'On its way to your watch.',
		phone: 'Phone', android_text: 'With the Android app, new messages open on your watch by themselves.', android_obtainium: 'Get the Android app with Obtainium', android_why: 'Recommended: Obtainium, a separate app, installs it from GitHub and tells you about updates.', android_same: 'This bridge has the same app too, but you won’t hear about updates:', android_get: 'Download the APK', android_connect: 'Connect this phone', in_browser: 'Continue in the browser',
		elsewhere: 'Without Android, Signal’s own notifications reach your watch as before. Open Sigwrist there to answer: the new message is in front.',
		push: 'Notifications from this page', push_text: 'Only for a device without Signal, or you get every message twice.', push_install: 'Add this page to your Home Screen and open it from there. Then you can turn on notifications.',
		push_on: 'Turn on', push_off: 'Turn off', push_denied: 'Your browser blocks notifications for this page.',
		chats: 'Chats', chats_text: 'Muted and pinned chats are taken from Signal on your phone. Choose something else here to override that on the watch. It changes nothing in Signal.', chats_none: 'Chats appear here with their first new message. Signal gives no older ones to this bridge.',
		synced: 'As in Signal', normal: 'Normal', favourite: 'Favourite', muted: 'Muted & Hidden', overridden: 'Overridden', in_signal: 'In Signal: ', signal_normal: 'normal', signal_pinned: 'pinned', signal_muted: 'muted', signal_until: 'muted until ', undo: 'Undo',
		settings: 'Settings', popups: 'Open new messages on the watch (Android)', favourites: 'Favourites and pinned chats at the top of the list',
		groups: 'Groups notify', groups_pause: 'Once, then after five quiet minutes', groups_all: 'For every message', groups_mentions: 'Only for mentions and replies to me',
		favourite_alerts: 'Groups chosen as a favourite here notify for every message', quick: 'Quick replies, one on each line', reactions: 'Reactions, with spaces between', language: 'Language', save: 'Save', saved: 'Saved.',
		account: 'Account', connected: 'The bridge is running.', not_connected: 'The bridge’s Signal part is not running. It starts again by itself.',
		trust: 'This server has to decrypt your messages to show them on a watch. Whoever runs it can read them.',
		logout: 'Sign out here', logout_others: 'Sign out all other browsers', logged_out: 'Other browsers are signed out.', disconnect: 'Unlink and delete everything', disconnect_yes: 'Delete everything', cancel: 'Cancel',
		disconnect_sure: 'This deletes your messages and keys from this bridge and disconnects your watch. Then also remove “Sigwrist” in Signal under Linked devices.',
		remove: 'Remove', seen: 'Last active', unofficial: 'Unofficial. Not connected with Signal Messenger or the Signal Foundation.', source: 'Source code (AGPL-3.0)',
		e: {
			slow_down: 'Too many tries. Wait a few minutes.', signal_unreachable: 'Signal can’t be reached at the moment. Try again soon.', link_expired: 'The code has expired. Show a new one.',
			link_failed: 'Linking didn’t work. Try again.', already_linked: 'This account is linked already. Sign in with a code instead.', user_not_allowed: 'This account may not use this bridge. Ask whoever runs it, and remove “Sigwrist” from your linked devices.',
			wrong_password: 'The setup password is not right.', wrong_code: 'That code is not right, or it is too old.', code_unknown: 'No watch shows these digits. Open the app on the watch again.', push_unknown: 'This browser’s notifications don’t work here.',
			settings_empty: 'Keep at least one quick reply and one reaction.', disconnect_failed: 'The bridge couldn’t delete its keys, so nothing was changed. Try again soon.', offline: 'No connection to the bridge.', other: 'That didn’t work. Try again.',
		},
	},
	de: {
		password: 'Einrichtungspasswort dieser Bridge', password_text: 'Wer die Bridge betreibt, hat es: SETUP_PASSWORD in ihren Einstellungen.',
		link_title: 'Signal-Konto verknüpfen', link_text: 'Die Bridge wird ein gekoppeltes Gerät deines Kontos, wie Signal auf einem Computer.', link_start: 'Code zeigen',
		link_step1: 'Öffne Signal auf dem Handy und geh zu Einstellungen → Gekoppelte Geräte.', link_step2: 'Tippe auf „Neues Gerät koppeln“ und scanne diesen Code.', link_step3: 'Falls Signal anbietet, Nachrichten zu übertragen, lehne ab.',
		link_wait: 'Warte auf dein Handy. Der Code gilt drei Minuten.', link_screen: 'Du brauchst einen zweiten Bildschirm, weil dein Handy den Code scannen muss.',
		again_title: 'Schon verknüpft?', again_text: 'Lass dir in Signal einen Code in deine „Notiz an mich“ schicken.', number: 'Deine Telefonnummer mit Ländervorwahl', send_code: 'Code schicken',
		code_sent: 'Falls diese Nummer hier verknüpft ist, steht jetzt ein Code in deiner Notiz an mich.', signin_code: 'Code aus der Notiz an mich', sign_in: 'Anmelden',
		watch: 'Uhr', watch_text: 'Öffne Sigwrist auf der Uhr und gib die sechs Ziffern ein, die sie zeigt.', watch_get: 'Uhren-App installieren', watch_code: 'Ziffern auf der Uhr', watch_connect: 'Verbinden',
		watch_connected: 'Deine Uhr ist verbunden.', in_app: 'Deine Uhr wird verbunden …', test: 'Testnachricht schicken', test_sent: 'Unterwegs zu deiner Uhr.',
		phone: 'Handy', android_text: 'Mit der Android-App öffnen sich neue Nachrichten von selbst auf der Uhr.', android_obtainium: 'Android-App mit Obtainium holen', android_why: 'Empfohlen: Obtainium, eine eigene App, installiert sie von GitHub und meldet Updates.', android_same: 'Dieselbe App gibt es auch von dieser Bridge, aber ohne Hinweis auf Updates:', android_get: 'APK herunterladen', android_connect: 'Dieses Handy verbinden', in_browser: 'Im Browser weitermachen',
		elsewhere: 'Ohne Android kommen die Mitteilungen von Signal wie bisher auf die Uhr. Zum Antworten öffnest du dort Sigwrist: Die neue Nachricht ist gleich zu sehen.',
		push: 'Mitteilungen von dieser Seite', push_text: 'Nur für ein Gerät ohne Signal, sonst kommt jede Nachricht doppelt.', push_install: 'Leg diese Seite auf den Home-Bildschirm und öffne sie von dort. Dann kannst du Mitteilungen einschalten.',
		push_on: 'Einschalten', push_off: 'Ausschalten', push_denied: 'Dein Browser blockiert Mitteilungen dieser Seite.',
		chats: 'Chats', chats_text: 'Stumme und angeheftete Chats werden von Signal auf deinem Telefon übernommen. Wähle hier etwas anderes, wenn es auf der Uhr anders sein soll. In Signal ändert das nichts.', chats_none: 'Chats erscheinen hier mit ihrer ersten neuen Nachricht. Ältere bekommt die Bridge von Signal nicht.',
		synced: 'Wie in Signal', normal: 'Normal', favourite: 'Favorit', muted: 'Stumm & ausgeblendet', overridden: 'Abweichend', in_signal: 'In Signal: ', signal_normal: 'normal', signal_pinned: 'angeheftet', signal_muted: 'stumm', signal_until: 'stumm bis ', undo: 'Rückgängig',
		settings: 'Einstellungen', popups: 'Neue Nachrichten auf der Uhr öffnen (Android)', favourites: 'Favoriten und angeheftete Chats oben in der Liste',
		groups: 'Gruppen melden sich', groups_pause: 'Einmal, dann nach fünf ruhigen Minuten', groups_all: 'Bei jeder Nachricht', groups_mentions: 'Nur bei Erwähnungen und Antworten an mich',
		favourite_alerts: 'Gruppen, die hier Favorit sind, melden sich bei jeder Nachricht', quick: 'Schnellantworten, eine pro Zeile', reactions: 'Reaktionen, mit Leerzeichen dazwischen', language: 'Sprache', save: 'Speichern', saved: 'Gespeichert.',
		account: 'Konto', connected: 'Die Bridge läuft.', not_connected: 'Der Signal-Teil der Bridge läuft nicht. Er startet von selbst neu.',
		trust: 'Dieser Server muss deine Nachrichten entschlüsseln, um sie auf der Uhr zu zeigen. Wer ihn betreibt, kann sie lesen.',
		logout: 'Hier abmelden', logout_others: 'Alle anderen Browser abmelden', logged_out: 'Andere Browser sind abgemeldet.', disconnect: 'Trennen und alles löschen', disconnect_yes: 'Alles löschen', cancel: 'Abbrechen',
		disconnect_sure: 'Das löscht deine Nachrichten und Schlüssel von dieser Bridge und trennt die Uhr. Entferne danach auch „Sigwrist“ in Signal unter Gekoppelte Geräte.',
		remove: 'Entfernen', seen: 'Zuletzt aktiv', unofficial: 'Inoffiziell. Keine Verbindung zu Signal Messenger oder der Signal Foundation.', source: 'Quellcode (AGPL-3.0)',
		e: {
			slow_down: 'Zu viele Versuche. Warte ein paar Minuten.', signal_unreachable: 'Signal ist gerade nicht erreichbar. Versuch es bald noch einmal.', link_expired: 'Der Code ist abgelaufen. Lass dir einen neuen zeigen.',
			link_failed: 'Das Verknüpfen hat nicht geklappt. Versuch es noch einmal.', already_linked: 'Dieses Konto ist schon verknüpft. Melde dich stattdessen mit einem Code an.', user_not_allowed: 'Dieses Konto darf diese Bridge nicht nutzen. Frag, wer sie betreibt, und entferne „Sigwrist“ aus deinen gekoppelten Geräten.',
			wrong_password: 'Das Einrichtungspasswort stimmt nicht.', wrong_code: 'Der Code stimmt nicht oder ist zu alt.', code_unknown: 'Keine Uhr zeigt diese Ziffern. Öffne die App auf der Uhr neu.', push_unknown: 'Mitteilungen dieses Browsers gehen hier nicht.',
			settings_empty: 'Behalte mindestens eine Schnellantwort und eine Reaktion.', disconnect_failed: 'Die Bridge konnte ihre Schlüssel nicht löschen, deshalb wurde nichts geändert. Versuch es bald noch einmal.', offline: 'Keine Verbindung zur Bridge.', other: 'Das hat nicht geklappt. Versuch es noch einmal.',
		},
	},
};

const $ = id => document.getElementById(id);
const show = (id, on) => { $(id).hidden = !on; };
const wait = ms => new Promise(done => { setTimeout(done, ms); });
const android = /Android/.test(navigator.userAgent);
const apple = /iPhone|iPad/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);
const installed = matchMedia('(display-mode: standalone)').matches || navigator.standalone === true;
// This page also opens inside the watch app's settings, where it can talk to the watch
const pebble = window.Pebble && typeof window.Pebble.sendMessage === 'function' ? window.Pebble : null;
const canPush = 'serviceWorker' in navigator && 'PushManager' in window;
let lang = localStorage.lang || (navigator.language.startsWith('de') ? 'de' : 'en');
let me = null;

const t = key => TEXT[lang][key];
function translate() {
	document.documentElement.lang = lang;
	document.querySelectorAll('[data-t]').forEach(el => { el.textContent = t(el.dataset.t); });
}

let noticeTimer;
function notice(text, ...more) {
	clearTimeout(noticeTimer);
	$('notice').replaceChildren(text, ...more);
	show('notice', true);
	noticeTimer = setTimeout(show, 8000, 'notice', false);
}
const failed = code => notice(t('e')[code] || t('e').other);

async function call(method, path, body) {
	let res, data;
	try {
		res = await fetch('/web/' + path, { method, headers: body ? { 'Content-Type': 'application/json' } : {}, body: body && JSON.stringify(body) });
		data = await res.json();
	} catch {
		throw { code: 'offline' };
	}
	if (!res.ok) throw { code: data.error };
	return data;
}

async function attempt(action, ...buttons) {
	buttons.forEach(b => { b.disabled = true; });
	try {
		await action();
	} catch (err) {
		if (!err.code) console.error(err);
		if (err.code === 'signed_out') await refresh(); else failed(err.code);
	}
	buttons.forEach(b => { b.disabled = false; });
}
const click = (id, action) => $(id).addEventListener('click', () => attempt(action, $(id)));
const submit = (id, action) => $(id).addEventListener('submit', e => {
	e.preventDefault();
	attempt(action, ...e.target.querySelectorAll('button'));
});

function row(title, detail, control) {
	const li = document.createElement('li'), text = document.createElement('span');
	text.textContent = title;
	if (detail) text.append(Object.assign(document.createElement('small'), { textContent: detail }));
	li.append(text, control);
	return li;
}

async function refresh() {
	me = await call('GET', 'me').catch(err => { if (err.code !== 'signed_out') failed(err.code); return null; });
	show('welcome', !me);
	show('home', !!me);
	show('disconnect', true);
	show('sure', false);
	if (!me) return;
	if (me.settings.lang !== lang) {
		lang = localStorage.lang = me.settings.lang;
		translate();
	}
	devices('watches', 'watch');
	devices('phones', 'android');
	$('who').textContent = me.user;
	show('logout-others', me.sessions > 0);
	$('state').textContent = t(me.connected ? 'connected' : 'not_connected');
	show('pbw', !pebble && me.files.includes('sigwrist.pbw'));
	show('android', android);
	show('elsewhere', !android);
	show('get-android', !pebble);
	show('apk', me.files.includes('sigwrist.apk'));
	show('connect-phone', !pebble);
	show('in-browser', !!pebble);
	const s = me.settings;
	$('popups').checked = s.popups;
	$('favourites').checked = s.favourites;
	$('groups').value = s.groups;
	$('favourite-alerts').checked = s.favourite_alerts;
	$('quick').value = s.quick.join('\n');
	$('reactions').value = s.reactions.join(' ');
	$('lang').value = s.lang;
	if (pebble) connectWatch();
	await Promise.all([showChats(), pushState()]);
}

function devices(list, kind) {
	$(list).replaceChildren(...me.devices.filter(d => d.kind === kind).map(d => {
		const b = Object.assign(document.createElement('button'), { textContent: t('remove'), className: 'second' });
		b.onclick = () => attempt(async () => {
			removed = true;
			await call('DELETE', 'devices/' + d.id);
			await refresh();
		}, b);
		return row(d.name || kind, `${t('seen')}: ${new Date(d.seen).toLocaleString(lang, { dateStyle: 'medium', timeStyle: 'short' })}`, b);
	}));
}

async function showChats() {
	const { chats } = await call('GET', 'chats');
	if (!chats.length) return $('chats').replaceChildren(row(t('chats_none'), '', ''));
	$('chats').replaceChildren(...chats.map(chatRow));
}

function inSignal({ muted, until, pinned }) {
	const day = new Date(until).toDateString() !== new Date().toDateString();
	const said = [pinned && t('signal_pinned'), muted && (until ? t('signal_until') + new Date(until).toLocaleString(lang, { dateStyle: day ? 'medium' : undefined, timeStyle: 'short' }) : t('signal_muted'))];
	return t('in_signal') + (said.filter(Boolean).join(', ') || t('signal_normal'));
}

function chatRow(c) {
	const choice = document.createElement('select');
	choice.ariaLabel = c.name;
	choice.append(...['', 'normal', 'favourite', 'muted'].map(value => new Option(t(value || 'synced'), value)));
	choice.value = c.choice;
	const li = row(c.name, c.signal ? inSignal(c.signal) : '', choice);
	if (c.choice) li.firstChild.append(Object.assign(document.createElement('small'), { className: 'overridden', textContent: t('overridden') }));
	const choose = async value => {
		const next = await call('POST', 'chats/' + c.id, { choice: value }).then(() => chatRow({ ...c, choice: value }), err => { choice.value = c.choice; throw err; });
		li.replaceWith(next);
		return next;
	};
	// Saved at once, and easily changed by accident while scrolling
	choice.onchange = () => attempt(async () => {
		const now = await choose(choice.value);
		const undo = Object.assign(document.createElement('button'), { textContent: t('undo') });
		undo.onclick = () => attempt(async () => {
			await call('POST', 'chats/' + c.id, { choice: c.choice });
			now.replaceWith(chatRow(c));
			show('notice', false);
		}, undo);
		notice(`${c.name}: ${t(choice.value || 'synced')} `, undo);
	}, choice);
	return li;
}

// --- signing in ---

click('link-start', async () => {
	const link = await call('POST', 'login/link', { lang, password: $('password').value });
	$('qr').src = link.qr;
	show('link-now', true);
	try {
		for (const end = Date.now() + link.expires * 1000 + 10000; Date.now() < end;) {
			await wait(1500);
			const state = await call('POST', 'login/linked', { secret: link.secret }).catch(err => {
				if (err.code !== 'offline') throw err; // the phone may switch networks meanwhile
				return {};
			});
			if (state.done) return await refresh();
		}
		throw { code: 'link_expired' };
	} finally {
		show('link-now', false);
		$('qr').removeAttribute('src');
	}
});
let codeSecret = '';
submit('number-form', async () => {
	codeSecret = (await call('POST', 'login/code', { number: $('number').value, password: $('password').value })).secret;
	show('code-form', true);
	$('signin-code').focus();
	notice(t('code_sent'));
});
submit('code-form', async () => {
	await call('POST', 'login/code', { secret: codeSecret, code: $('signin-code').value });
	$('signin-code').value = '';
	show('code-form', false);
	await refresh();
});

// --- everything else ---

submit('watch-form', async () => {
	await call('POST', 'link', { code: $('code').value });
	$('code').value = '';
	await refresh();
	notice(t('watch_connected'));
});
click('connect-phone', async () => {
	const { code } = await call('POST', 'phone');
	location.href = `sigwrist://connect?server=${encodeURIComponent(location.origin)}&code=${code}`;
});
click('test', async () => {
	await call('POST', 'test');
	notice(t('test_sent'));
});
submit('settings-form', async () => {
	await call('POST', 'settings', { lang: $('lang').value, popups: $('popups').checked, favourites: $('favourites').checked, groups: $('groups').value,
		favourite_alerts: $('favourite-alerts').checked, quick: $('quick').value.split('\n'), reactions: $('reactions').value.split(/\s+/) });
	await refresh();
	notice(t('saved'));
});
click('logout', async () => { await call('POST', 'logout'); await refresh(); });
click('logout-others', async () => {
	await call('POST', 'logout/others');
	await refresh();
	notice(t('logged_out'));
});
const ask = on => { show('disconnect', !on); show('sure', on); };
click('disconnect', async () => ask(true));
click('disconnect-no', async () => ask(false));
click('disconnect-yes', async () => { await call('POST', 'disconnect'); await refresh(); });

// --- inside the Pebble app ---

const watchSays = message => Promise.race([pebble.sendMessage('pkjs', message), wait(5000)]).then(a => (a && !a.error ? a : {}), () => ({}));
let connecting = false, removed = false;

async function connectWatch() {
	if (connecting || removed) return;
	connecting = true;
	show('add-watch', false);
	show('in-app', true);
	let done = false, fresh = false;
	for (let i = 0; i < 8 && !done; i++) {
		const watch = await watchSays({ type: 'get' });
		if (watch.linked) done = true;
		else if (watch.code) done = fresh = await call('POST', 'link', { code: watch.code }).then(() => true, () => false);
		if (!done) await wait(1000);
	}
	show('in-app', false);
	show('add-watch', !done);
	if (fresh) {
		await refresh();
		notice(t('watch_connected'));
	}
	connecting = done; // no need to ask again
}
click('in-browser', async () => { await pebble.openUrl(location.origin); });

// --- notifications ---

const subscription = async () => canPush && (await navigator.serviceWorker.ready).pushManager.getSubscription();
async function pushState() {
	show('push', !android && !pebble && (canPush || apple));
	const install = apple && !installed;
	const sub = install ? null : await subscription();
	const on = !!sub && me.push.some(p => p.endpoint === sub.endpoint);
	$('push-text').textContent = t(install ? 'push_install' : 'push_text');
	show('push-on', !install && !on);
	show('push-off', on);
}
click('push-on', async () => {
	if (await Notification.requestPermission() !== 'granted') return notice(t('push_denied'));
	const key = Uint8Array.from(atob(me.vapid.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0));
	const sub = await (await navigator.serviceWorker.ready).pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
	await call('POST', 'push', sub.toJSON());
	await refresh();
});
click('push-off', async () => {
	const sub = await subscription();
	if (sub) {
		await call('POST', 'push/remove', { endpoint: sub.endpoint });
		await sub.unsubscribe();
	}
	await refresh();
});

translate();
if (canPush) navigator.serviceWorker.register('/sw.js');
(async () => {
	if (pebble) {
		setInterval(watchSays, 60000, { type: 'get' }); // keeps the watch app open
		const known = await call('GET', 'me').catch(() => null);
		if (!known && (await watchSays({ type: 'get' })).linked) { // the watch vouches for its wearer
			const { code } = await watchSays({ type: 'session' });
			if (code) await call('POST', 'login/watch', { code }).catch(() => {});
		}
	}
	await refresh();
})();
document.addEventListener('visibilitychange', () => {
	if (!document.hidden && me && !document.activeElement.matches('input, textarea, select')) refresh();
});
