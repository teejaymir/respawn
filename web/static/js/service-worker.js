// Service worker of the installable app (served at /sw.js, see internal/webapp).
//
// It does three things and nothing else:
//   1. When the server cannot be reached, a navigation shows the offline page (/offline) instead of
//      the browser's error page.
//   2. Files with a version in their address (/static/css/main.css?v=0123…) are kept and answered
//      without a request – their content at that address never changes.
//   3. Push messages (internal/webpush): a message from the server is shown as a notification, a tap
//      on it opens the page it names, and a subscription the browser renews is reported to the server.
//
// Everything else goes to the network untouched: pages, HTMX fragments, forms, media. Pages show
// personal data ("Meine LAN"), so no page is ever stored here. The one stored page is /offline,
// fetched without cookies, so it is the same for everybody and holds nothing personal.
(() => {
  "use strict";

  // Bump the number when the way things are stored changes; the old cache is deleted on activation.
  const CACHE_NAME = "respawn-app-v1";
  const OFFLINE_URL = "/offline";
  // The offline page is fetched again in the background when the stored copy is older than this
  // (an update of the page or of the theme would otherwise never reach a device).
  const MAX_OFFLINE_PAGE_AGE_MILLISECONDS = 12 * 60 * 60 * 1000;

  // ---------- Installation: keep the offline page and what it needs ----------

  // fetchOfflinePage loads /offline anonymously and bypasses the HTTP cache, so the stored copy is
  // current and the same for every visitor.
  function fetchOfflinePage() {
    return fetch(OFFLINE_URL, { credentials: "omit", cache: "reload" });
  }

  // storeOfflinePage stores the offline page and the versioned files it links (stylesheets, scripts),
  // so it looks like the rest of the site without a connection.
  async function storeOfflinePage(cache) {
    const response = await fetchOfflinePage();
    if (!response.ok) throw new Error("offline page answered " + response.status);
    const html = await response.clone().text();
    await cache.put(OFFLINE_URL, response);
    const versionedAddresses = [...html.matchAll(/(?:href|src)="([^"]+\?v=[^"]+)"/g)].map((match) => match[1]);
    await Promise.all(
      versionedAddresses.map(async (address) => {
        const request = new Request(address, { credentials: "omit" });
        if (!(await cache.match(request))) await storeVersionedFile(cache, request, await fetch(request));
      }),
    );
  }

  self.addEventListener("install", (event) => {
    event.waitUntil(
      (async () => {
        await storeOfflinePage(await caches.open(CACHE_NAME));
        await self.skipWaiting();
      })(),
    );
  });

  self.addEventListener("activate", (event) => {
    event.waitUntil(
      (async () => {
        const cacheNames = await caches.keys();
        await Promise.all(cacheNames.filter((name) => name !== CACHE_NAME).map((name) => caches.delete(name)));
        await self.clients.claim();
      })(),
    );
  });

  // ---------- Versioned files ----------

  // isVersionedFile reports whether a request is a same-origin GET for an address with ?v=. Assets of
  // the theme folder never count: every theme serves them under the same address, so whatever a
  // theme.css puts behind it is no version – another theme would get the stored file.
  function isVersionedFile(request) {
    const address = new URL(request.url);
    if (address.pathname.startsWith("/theme/assets/")) return false;
    return request.method === "GET" && address.origin === self.location.origin && address.searchParams.has("v");
  }

  // storeVersionedFile stores a successful answer and removes older versions of the same file
  // (same path, other ?v=), so the cache does not grow with every update.
  async function storeVersionedFile(cache, request, response) {
    if (response.status !== 200) return response; // no errors, no partial (206) answers
    const path = new URL(request.url).pathname;
    for (const storedRequest of await cache.keys()) {
      const storedAddress = new URL(storedRequest.url);
      if (storedAddress.pathname === path && storedRequest.url !== request.url) await cache.delete(storedRequest);
    }
    await cache.put(request, response.clone());
    return response;
  }

  // answerVersionedFile answers from the cache; on a miss it asks the network and stores the answer.
  async function answerVersionedFile(request) {
    const cache = await caches.open(CACHE_NAME);
    const storedResponse = await cache.match(request);
    if (storedResponse) return storedResponse;
    return storeVersionedFile(cache, request, await fetch(request));
  }

  // ---------- Pages: network first, the offline page when there is none ----------

  // isGatewayError reports whether an answer comes from a proxy in front of the app that cannot
  // reach it (502, 503, 504) and not from the app itself: the app marks every answer with the header
  // Respawn-App (internal/server), a proxy's error page lacks it. An error page of the app stays as
  // it is. The Content-Security-Policy is no such mark – some proxies send one with their own pages.
  function isGatewayError(response) {
    return [502, 503, 504].includes(response.status) && !response.headers.has("Respawn-App");
  }

  // answerNavigation asks the server; without a connection (or behind a proxy that cannot reach the
  // app) the stored offline page is the answer. After a successful answer the offline page is
  // refreshed in the background when its copy is old.
  async function answerNavigation(event) {
    try {
      const response = await fetch(event.request);
      if (!isGatewayError(response)) {
        event.waitUntil(refreshOfflinePageIfOld());
        return response;
      }
    } catch (error) {
      // no connection: fall through to the offline page
    }
    const cache = await caches.open(CACHE_NAME);
    return (await cache.match(OFFLINE_URL)) ?? Response.error();
  }

  // refreshOfflinePageIfOld fetches the offline page again when the stored copy is older than
  // MAX_OFFLINE_PAGE_AGE_MILLISECONDS (the age comes from the Date header of the stored answer).
  async function refreshOfflinePageIfOld() {
    try {
      const cache = await caches.open(CACHE_NAME);
      const storedPage = await cache.match(OFFLINE_URL);
      const storedAt = storedPage ? Date.parse(storedPage.headers.get("Date")) : 0;
      if (Number.isNaN(storedAt) || Date.now() - storedAt >= MAX_OFFLINE_PAGE_AGE_MILLISECONDS) {
        await storeOfflinePage(cache);
      }
    } catch (error) {
      // the stored copy stays; the next navigation tries again
    }
  }

  self.addEventListener("fetch", (event) => {
    const request = event.request;
    if (request.mode === "navigate" && request.method === "GET") {
      event.respondWith(answerNavigation(event));
    } else if (isVersionedFile(request)) {
      event.respondWith(answerVersionedFile(request));
    }
    // everything else: no respondWith, the browser asks the network as usual
  });

  // ---------- Push messages ----------

  // The server sends {"title", "body", "url"} (webpush.EncodePayload): the texts are finished, the url
  // is a path of this site. The worker holds no texts of its own.

  // showPushNotification shows the message of a push event. Every push must end in a notification
  // (the browser was promised that when the member allowed it – otherwise it shows a generic one
  // of its own), so a message that cannot be read still shows, with the site's address as title.
  async function showPushNotification(event) {
    let message = {};
    try {
      message = event.data.json();
    } catch (error) {
      // no usable payload: show the fallback below
    }
    const title = typeof message.title === "string" && message.title ? message.title : new URL(self.registration.scope).host;
    await self.registration.showNotification(title, {
      body: typeof message.body === "string" ? message.body : "",
      icon: "/app-icon/192",
      data: { url: typeof message.url === "string" ? message.url : "" },
    });
  }

  self.addEventListener("push", (event) => {
    event.waitUntil(showPushNotification(event));
  });

  // addressOnThisSite turns the path of a message into an absolute address – only if it stays on
  // this site; anything else (another host, a "//host" path, a script address) is refused.
  function addressOnThisSite(path) {
    try {
      const address = new URL(path, self.location.origin);
      return address.origin === self.location.origin ? address.href : "";
    } catch (error) {
      return "";
    }
  }

  // openNotificationTarget brings the site's window to the front and shows the page of the message
  // there; without an open window a new one opens. A message without a usable address opens "Meine LAN".
  async function openNotificationTarget(path) {
    const target = addressOnThisSite(path) || new URL("/dashboard", self.location.origin).href;
    const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    for (const openWindow of windows) {
      try {
        await openWindow.focus();
        await openWindow.navigate(target);
        return;
      } catch (error) {
        // this window cannot be used (closed meanwhile, not allowed to navigate): try the next one
      }
    }
    await self.clients.openWindow(target);
  }

  self.addEventListener("notificationclick", (event) => {
    event.notification.close();
    event.waitUntil(openNotificationTarget(event.notification.data?.url));
  });

  // The browser can retire a subscription (the push service changed it, the member reset the
  // permission). With the server key of the old one a new subscription is made and reported, so
  // messages keep arriving without the member doing anything. The cookies of the login go with
  // the request; without a login the server refuses it and the member adds the device again.
  async function renewSubscription(event) {
    const serverKey = event.oldSubscription?.options?.applicationServerKey;
    if (!serverKey) return;
    try {
      const subscription = await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: serverKey });
      const details = subscription.toJSON();
      await fetch("/account/push/subscriptions", {
        method: "POST",
        headers: { "HX-Request": "true" },
        body: new URLSearchParams({ endpoint: details.endpoint, p256dh: details.keys.p256dh, auth: details.keys.auth }),
      });
    } catch (error) {
      // the member can add the device again under Mein Konto
    }
  }

  self.addEventListener("pushsubscriptionchange", (event) => {
    event.waitUntil(renewSubscription(event));
  });
})();
