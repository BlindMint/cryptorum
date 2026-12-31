/// <reference lib="webworker" />

import { build, files, version } from '$service-worker';

const worker = self as unknown as ServiceWorkerGlobalScope;

const APP_CACHE = `cryptorum-app-${version}`;
const STATIC_CACHE = `cryptorum-static-${version}`;
const CACHES = [APP_CACHE, STATIC_CACHE];
const APP_SHELL = '/';
const BYPASS_PREFIXES = ['/api', '/opds', '/kobo'];
const NETWORK_ONLY_PATHS = new Set(['/_app/version.json', '/_app/env.js']);

const appAssets = [APP_SHELL, ...build];
const staticAssets = files.filter(
	(asset) =>
		!asset.endsWith('.map') &&
		!asset.endsWith('.md') &&
		!asset.endsWith('/LICENSE') &&
		!asset.startsWith('/icons/tabler/') &&
		!asset.startsWith('/fonts/')
);

function sameOrigin(url: URL): boolean {
	return url.origin === worker.location.origin;
}

function shouldBypass(url: URL): boolean {
	if (!sameOrigin(url)) return true;
	if (NETWORK_ONLY_PATHS.has(url.pathname)) return true;
	return BYPASS_PREFIXES.some(
		(prefix) => url.pathname === prefix || url.pathname.startsWith(`${prefix}/`)
	);
}

async function cacheAll(cacheName: string, assets: string[]): Promise<void> {
	const cache = await caches.open(cacheName);
	await cache.addAll(assets);
}

worker.addEventListener('install', (event) => {
	event.waitUntil(
		Promise.all([cacheAll(APP_CACHE, appAssets), cacheAll(STATIC_CACHE, staticAssets)]).then(() =>
			worker.skipWaiting()
		)
	);
});

worker.addEventListener('message', (event) => {
	if (event.data && typeof event.data === 'object' && event.data.type === 'SKIP_WAITING') {
		void worker.skipWaiting();
	}
});

worker.addEventListener('activate', (event) => {
	event.waitUntil(
		caches
			.keys()
			.then((keys) =>
				Promise.all(keys.filter((key) => !CACHES.includes(key)).map((key) => caches.delete(key)))
			)
			.then(() => worker.clients.claim())
	);
});

worker.addEventListener('fetch', (event) => {
	const { request } = event;

	if (request.method !== 'GET') {
		return;
	}

	const url = new URL(request.url);
	if (shouldBypass(url)) {
		return;
	}

	if (request.mode === 'navigate') {
		event.respondWith(
			fetch(request)
				.then((response) => {
					const contentType = response.headers.get('content-type') || '';
					if (response.ok && contentType.includes('text/html')) {
						const copy = response.clone();
						caches.open(APP_CACHE).then((cache) => cache.put(APP_SHELL, copy));
					}
					return response;
				})
				.catch(() => caches.match(APP_SHELL).then((response) => response ?? Response.error()))
		);
		return;
	}

	event.respondWith(
		caches.match(request).then((cached) => {
			if (cached) {
				return cached;
			}

			return fetch(request).then((response) => {
				if (
					response.ok &&
					!NETWORK_ONLY_PATHS.has(url.pathname) &&
					(url.pathname.startsWith('/_app/immutable/') ||
						url.pathname.startsWith('/icons/') ||
						url.pathname.startsWith('/fonts/') ||
						url.pathname === '/manifest.webmanifest')
				) {
					const copy = response.clone();
					caches.open(STATIC_CACHE).then((cache) => cache.put(request, copy));
				}
				return response;
			});
		})
	);
});
