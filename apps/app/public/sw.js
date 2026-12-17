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
function buildNotification(payload, texts) {
  const locale = pickLocale(payload.locale, texts)
  const reasons = (texts[locale] && texts[locale].reasons) || {}
  const text = reasons[payload.reason] || reasons.fallback || ''
  return {
    title: fill(text, { number: payload.task_number }),
    options: {
      body: String(payload.title || ''),
      // One notification per task: a newer one replaces an older one.
      tag: 'task-' + payload.task_id,
      data: { url: '/' + locale + '/tasks/' + payload.task_id },
      lang: locale,
    },
  }
}

if (
  typeof self !== 'undefined' &&
  typeof self.addEventListener === 'function' &&
  typeof window === 'undefined'
) {
  let texts = null
  const loadTexts = () => {
    if (!texts) texts = fetch('/push-texts.json', { cache: 'no-cache' }).then((response) => response.json())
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
    if (!payload || !payload.task_id) return
    event.waitUntil(
      loadTexts().then((all) => {
        const note = buildNotification(payload, all)
        return self.registration.showNotification(note.title, note.options)
      }),
    )
  })

  self.addEventListener('notificationclick', (event) => {
    event.notification.close()
    const url = new URL(event.notification.data.url, self.location.origin).href
    event.waitUntil(
      self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((windows) => {
        const open = windows.find((client) => 'navigate' in client)
        if (open) return open.navigate(url).then((client) => client && client.focus())
        return self.clients.openWindow(url)
      }),
    )
  })
}

if (typeof module !== 'undefined' && module.exports) {
  module.exports = { pickLocale, fill, buildNotification }
}
