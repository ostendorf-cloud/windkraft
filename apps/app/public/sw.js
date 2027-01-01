// SPDX-License-Identifier: Elastic-2.0

// The service worker of windkraft. It does one thing: it shows a notification for a web push and opens the
// task, the inbox or the runners when the person clicks it. It tracks nothing and sends nothing. The only request it makes is the one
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

/** A time of the payload in the locale of the text and the time zone of the device. */
function timeOf(value, locale) {
  const time = new Date(value || '')
  if (Number.isNaN(time.getTime())) return ''
  return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }).format(time)
}

/**
 * The notification for a payload of the API (`PushPayload`): the title says what is wanted, the body is
 * the title of the task, or the name of the runner for a message about a runner. `texts` maps a locale to
 * `{ reasons: { <reason>: <text> }, causes: { <cause>: <text> }, messages: { <name>: <text> } }`.
 *
 * A push for several notifications (`grouped`) says how many, names one of them and leads to the inbox. An
 * urgent one says so, stays until the person acts on it and sounds again when it replaces another.
 */
function buildNotification(payload, texts, base = '/') {
  const target = targetOf(payload)
  if (!target) return fallbackNotification(payload, base)
  const locale = pickLocale(payload.locale, texts || {})
  const of = (group) => (texts && texts[locale] && texts[locale][group]) || {}
  const reasons = of('reasons')
  const secret = payload.secret
  // A caught secret says which login to replace, so its source picks the text. A message about a runner
  // never falls back to a text about a task.
  // Each cause of a silent orchestrator has a text of its own.
  const orchestrator = payload.orchestrator
  const cause = orchestrator && reasons['orchestrator_' + orchestrator.cause]
  const text = secret
    ? reasons['secret_' + secret.source] || reasons.secret_caught || ''
    : cause ||
      reasons['rental_' + payload.rental] ||
      reasons[payload.reason] ||
      (payload.task_id ? reasons.fallback : '') ||
      ''
  if (!text) return fallbackNotification(payload, base)
  const messages = of('messages')
  const urgent = payload.level === 'urgent'
  const grouped = payload.reason === 'grouped'
  const title = fill(
    text,
    secret
      ? { name: secret.name, runner: secret.runner }
      : {
          number: payload.task_number,
          count: payload.count,
          cause: of('causes')[payload.cause] || payload.cause,
          time: timeOf(payload.since, locale),
        },
  )
  const name = String(payload.title || '')
  const counts = orchestrator && messages.orchestrator_counts
  return {
    title: urgent && messages.urgent ? fill(messages.urgent, { text: title }) : title,
    options: {
      body: counts
        ? countsOfSilence(counts, orchestrator)
        : grouped && messages.grouped_body
          ? fill(messages.grouped_body, { title: name, more: payload.count - 1 })
          : name,
      // One notification per task or runner: a newer one replaces an older one.
      tag: target.tag,
      data: { url: base + locale + target.path },
      lang: locale,
      ...loudness(payload),
    },
  }
}

/**
 * How many items a silent orchestrator left to the person and how many stay held, with the numbers of the
 * held ones. The payload names only the first of them.
 */
function countsOfSilence(text, orchestrator) {
  const counts = fill(text, { moved: orchestrator.moved, held: orchestrator.held_total })
  const numbers = (orchestrator.held || []).map((item) => '#' + item.number)
  if (!numbers.length) return counts
  if (orchestrator.held_total > numbers.length) numbers.push('…')
  return counts + ' (' + numbers.join(', ') + ')'
}

/** How a notification makes itself heard. An urgent one also stays until the person acts on it. */
function loudness(payload) {
  if (payload.level === 'urgent') return { renotify: true, requireInteraction: true }
  return payload.reason === 'grouped' ? { renotify: true } : {}
}

/**
 * What a payload is about: several items, a caught secret, a task or a runner, or null. A caught secret has a tag of its
 * own per login, so nothing about the task hides it. A run of a chat or of the sorting has no task, and the
 * click then opens the start page.
 */
function targetOf(payload) {
  if (!payload) return null
  if (payload.reason === 'grouped') return { tag: 'grouped', path: '/inbox' }
  // What a silent orchestrator leaves waits in the inbox.
  if (payload.reason === 'orchestrator_not_reacting') return { tag: 'orchestrator', path: '/inbox' }
  // A usage review is about no task: its report is read below the usage page.
  if (payload.reason === 'usage_review') return { tag: 'usage-review', path: '/usage/reviews' }
  // A rented server shows with the hosts. Its name is the title, and a newer state replaces the older one.
  if (payload.reason === 'rental') return { tag: 'rental-' + payload.title, path: '/hosts' }
  // A proposal is decided in the inbox. It may be about no task.
  if (payload.reason === 'proposal') {
    return { tag: ['proposal', payload.task_id].filter(Boolean).join('-'), path: '/inbox' }
  }
  const task = payload.task_id ? '/tasks/' + payload.task_id : ''
  const secret = payload.secret
  if (secret) return { tag: ['secret', secret.runner, secret.source, secret.name].join('-'), path: task }
  if (payload.task_id) return { tag: 'task-' + payload.task_id, path: task }
  if (payload.runner_id) return { tag: 'runner-' + payload.runner_id, path: '/runners' }
  return null
}

/**
 * A notification without the texts: a push must always show something. The title of the payload is the
 * best text there is, and the page of the app is where a click goes.
 */
function fallbackNotification(payload, base = '/') {
  const title = payload && payload.title ? String(payload.title) : 'Windkraft'
  const target = targetOf(payload)
  const locale = payload && payload.locale ? String(payload.locale) : 'en-US'
  return {
    title,
    options: {
      tag: target ? target.tag : 'windkraft',
      data: { url: target ? base + locale + target.path : base },
      lang: locale,
      ...(target ? loudness(payload) : {}),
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
    // Without a task, a runner or a secret there is nothing to translate, and a failed load of the texts
    // must not hide the push.
    if (!targetOf(payload)) {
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
