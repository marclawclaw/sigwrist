'use strict';
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', e => e.waitUntil(self.clients.claim()));
self.addEventListener('push', e => {
	let n = {};
	try { n = e.data.json().notification; } catch { /* show something anyway, browsers insist on it */ }
	e.waitUntil(self.registration.showNotification(n.title || 'Signal', { body: n.body || '', tag: n.tag, renotify: !!n.tag, icon: '/icon-192.png' }));
});
self.addEventListener('notificationclick', e => {
	e.notification.close();
	e.waitUntil(self.clients.matchAll({ type: 'window' }).then(list => list.length ? list[0].focus() : self.clients.openWindow('/')));
});
