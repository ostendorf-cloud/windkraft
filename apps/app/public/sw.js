// SPDX-License-Identifier: Elastic-2.0

// The service worker of windkraft. It does one thing: it shows a notification for a web push and opens the
// task when the person clicks it. It tracks nothing and sends nothing. The only request it makes is the one
// for push-texts.json, the texts of the notification in each language. That file is generated from the
// message files of the app by `task generate:web-push`.

/** The locale to use: the one of the payload, else the same language, else the first one. */
function pickLocale(locale, texts) {
  const known = Object.keys(texts)
  if (known.includes(locale)) return locale
  const language = String(locale || '').split('-')[0]
  return known.find((item) => item.split('-')[0] === language) || known[0]
}

/** The text of a message with its named placeholders filled in. */
function fill(text, values) {
  return String(text).replace(/\{(\w+)\}/g, (match, name) => (name in values ? String(values[name]) : match))
}

/**
 * The notification for a payload of the API (`PushPayload`): the title says what is wanted, the body is
 * the title of the task. `texts` maps a locale to `{ reasons: { <reason>: <text> } }`.
 */
function buildNotification(payload, texts, base = '/') {
  if (!payload || !payload.task_id) return fallbackNotification(payload, base)
  const locale = pickLocale(payload.locale, texts || {})
  const reasons = (texts && texts[locale] && texts[locale].reasons) || {}
  const text = reasons[payload.reason] || reasons.fallback || ''
  if (!text) return fallbackNotification(payload, base)
  return {
    title: fill(text, { number: payload.task_number }),
    options: {
      body: String(payload.title || ''),
      // One notification per task: a newer one replaces an older one.
      tag: 'task-' + payload.task_id,
      data: { url: base + locale + '/tasks/' + payload.task_id },
      lang: locale,
    },
  }
}

/**
 * A notification without the texts: a push must always show something. The title of the payload is the
 * best text there is, and the page of the app is where a click goes.
 */
function fallbackNotification(payload, base = '/') {
  const title = payload && payload.title ? String(payload.title) : 'windkraft'
  const known = payload && payload.task_id
  const locale = payload && payload.locale ? String(payload.locale) : 'en-US'
  return {
    title,
    options: {
      tag: known ? 'task-' + payload.task_id : 'windkraft',
      data: { url: known ? base + locale + '/tasks/' + payload.task_id : base },
      lang: locale,
    },
  }
}

/** The path of a task in any language, or null when the address is not a task. */
function taskPath(address) {
  const match = /\/tasks\/([^/?#]+)/.exec(String(address))
  return match ? match[1] : null
}

/** A window that already shows this task. A window on something else is never taken over. */
function findTaskWindow(windows, address) {
  const task = taskPath(address)
  if (!task) return null
  return windows.find((client) => taskPath(new URL(client.url).pathname) === task) || null
}

if (
  typeof self !== 'undefined' &&
  typeof self.addEventListener === 'function' &&
  typeof window === 'undefined'
) {
  let texts = null
  // The worker sits at the root of the app, so its scope is the base path of the app, with a
  // trailing slash. The files and the pages of the app are below it.
  const base = new URL(self.registration.scope).pathname
  // A load that failed is not kept, so the next push tries again.
  const loadTexts = () => {
    if (!texts) {
      texts = fetch(base + 'push-texts.json', { cache: 'no-cache' })
        .then((response) => {
          if (!response.ok) throw new Error('push-texts.json answered ' + response.status)
          return response.json()
        })
        .catch((error) => {
          texts = null
          throw error
        })
    }
    return texts
  }

  self.addEventListener('install', () => self.skipWaiting())
  self.addEventListener('activate', (event) => event.waitUntil(self.clients.claim()))

  self.addEventListener('push', (event) => {
    let payload
    try {
      payload = event.data ? event.data.json() : null
    } catch {
      payload = null
    }
    const show = (note) => self.registration.showNotification(note.title, note.options)
    // Without a task there is nothing to translate, and a failed load of the texts must not hide the push.
    if (!payload || !payload.task_id) {
      event.waitUntil(show(fallbackNotification(payload, base)))
      return
    }
    event.waitUntil(
      loadTexts()
        .then((all) => buildNotification(payload, all, base))
        .catch(() => fallbackNotification(payload, base))
        .then(show),
    )
  })

  self.addEventListener('notificationclick', (event) => {
    event.notification.close()
    const url = new URL(event.notification.data.url, self.location.origin).href
    event.waitUntil(
      self.clients
        .matchAll({ type: 'window', includeUncontrolled: true })
        .then((windows) => {
          // A window on this task gets the focus. Any other window stays where it is.
          const open = findTaskWindow(windows, url)
          if (!open) return self.clients.openWindow(url)
          return Promise.resolve()
            .then(() => open.focus())
            .catch(() => self.clients.openWindow(url))
        })
        .catch(() => self.clients.openWindow(url)),
    )
  })
}

if (typeof module !== 'undefined' && module.exports) {
  module.exports = { pickLocale, fill, buildNotification, fallbackNotification, taskPath, findTaskWindow }
}
