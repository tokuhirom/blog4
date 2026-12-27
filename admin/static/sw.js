// Service Worker for Blog4 Admin
// Required for Web Share Target API

// Bump this when the caching strategy changes, so that old caches are dropped.
const CACHE_NAME = 'blog4-admin-v3';
const STATIC_PREFIX = '/admin/static/';
// Bundles built by admin/build.js have a content hash in the file name, so a cached copy never
// goes stale. Everything else (admin.css etc.) keeps the same URL when its content changes.
const HASHED_BUNDLE = /\.[0-9a-f]{8}\.js$/;

// Install event - activate the new version immediately
self.addEventListener('install', (event) => {
    console.log('[SW] Installing service worker');
    event.waitUntil(self.skipWaiting());
});

// Activate event - clean up old caches
self.addEventListener('activate', (event) => {
    console.log('[SW] Activating service worker');
    event.waitUntil(
        caches
            .keys()
            .then((cacheNames) => {
                return Promise.all(
                    cacheNames.map((cacheName) => {
                        if (cacheName !== CACHE_NAME) {
                            console.log('[SW] Deleting old cache:', cacheName);
                            return caches.delete(cacheName);
                        }
                        return Promise.resolve();
                    }),
                );
            })
            .then(() => self.clients.claim()),
    );
});

async function fetchAndCache(request, options) {
    const response = await fetch(request, options);
    if (response.status === 200) {
        const cache = await caches.open(CACHE_NAME);
        await cache.put(request, response.clone());
    }
    return response;
}

async function cacheFirst(request) {
    return (await caches.match(request)) || fetchAndCache(request);
}

async function networkFirst(request) {
    try {
        // 'no-cache' revalidates with the server instead of trusting the browser's HTTP cache.
        return await fetchAndCache(request, { cache: 'no-cache' });
    } catch (error) {
        const cached = await caches.match(request);
        if (cached) {
            return cached;
        }
        throw error;
    }
}

// Fetch event - only static assets are cached. Pages and API requests go straight to the network.
self.addEventListener('fetch', (event) => {
    const url = new URL(event.request.url);
    if (event.request.method !== 'GET' || !url.pathname.startsWith(STATIC_PREFIX)) {
        return;
    }

    event.respondWith(
        HASHED_BUNDLE.test(url.pathname) ? cacheFirst(event.request) : networkFirst(event.request),
    );
});
