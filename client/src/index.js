// @cslug/client: what the browser side of a cslug app uses.
import { createApp } from 'vue'
import { pageData } from './data.js'
import { formatIcu } from './icu.js'

export { pageData, sharedData } from './data.js'
export { formatIcu } from './icu.js'

/** Longest wait for an idle moment before an `idle` island mounts anyway. */
const IDLE_TIMEOUT_MS = 2000

/**
 * Mounts every <cslug-island> when its condition is met (load, idle, visible, media:<query>). Each island is its own
 * Vue app, mounted in place of the server's fallback HTML; `setup` installs app-wide plugins.
 */
export function mountIslands(options = {}) {
  const data = pageData()
  for (const el of document.querySelectorAll('cslug-island:not([data-mounted])')) {
    const id = el.dataset.island
    const mode = el.dataset.hydrate ?? 'load'
    const mount = async () => {
      if (el.dataset.mounted) return
      el.dataset.mounted = 'pending'
      const url = data.islands[id]
      if (!url) throw new Error(`[cslug] no chunk for island ${id}: run the Vite build`)
      const component = (await import(/* @vite-ignore */ url)).default
      const props = JSON.parse(el.dataset.props ?? '{}')
      const app = createApp(component, props)
      options.setup?.(app, { id, element: el })
      el.replaceChildren()
      app.mount(el)
      el.dataset.mounted = 'true'
    }
    const run = () => {
      mount().catch((e) => {
        el.dataset.mounted = 'failed'
        console.error(e)
      })
    }
    if (mode === 'load') run()
    else if (mode === 'idle') {
      if ('requestIdleCallback' in window) requestIdleCallback(run, { timeout: IDLE_TIMEOUT_MS })
      else setTimeout(run, 1)
    } else if (mode === 'visible') {
      const observer = new IntersectionObserver((entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          observer.disconnect()
          run()
        }
      })
      observer.observe(el.firstElementChild ?? el)
    } else if (mode.startsWith('media:')) {
      const mq = matchMedia(mode.slice(6))
      if (mq.matches) run()
      else mq.addEventListener('change', run, { once: true })
    } else run()
  }
}

/** Translation for islands: the namespaces declared with view.Lang on the server. */
export function useT() {
  const data = pageData()
  const locale = data.locale
  return {
    locale,
    t: (key, params) => {
      const message = data.messages[key]
      if (message === undefined) {
        console.warn(`[cslug] missing translation "${key}": add its namespace with view.Lang(...)`)
        return key
      }
      return formatIcu(message, params, locale)
    },
    tr: (value) => pick(value, data.chain),
    formatMoney: (amount, currency) => formatMoney(amount, currency, locale),
    formatDate: (value, style) => formatDate(value, style, locale),
    formatDuration: (minutes) => formatDuration(minutes, locale),
  }
}

/** The text for the page's locale from translated content ({ fr, en }). */
export function pick(value, chain = pageData().chain) {
  if (value === null || value === undefined) return ''
  if (typeof value === 'string') return value
  for (const l of chain) if (value[l]) return value[l]
  return Object.values(value).find(Boolean) ?? ''
}

/** Money given in minor units (integer cents): formatMoney(220000, 'EUR') → "€2,200.00". */
export function formatMoney(amount, currency, locale = pageData().locale) {
  const f = new Intl.NumberFormat(locale, { style: 'currency', currency })
  const digits = f.resolvedOptions().maximumFractionDigits ?? 2
  return f.format(Number(amount) / 10 ** digits)
}

const DATE_STYLES = { short: 'short', medium: 'medium', long: 'long', full: 'full' }

/** A calendar date ('YYYY-MM-DD', shown as is) or an instant (shown in the app's time zone). */
export function formatDate(value, style = 'medium', locale = pageData().locale) {
  const calendar = typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value)
  const date = calendar ? new Date(`${value}T12:00:00Z`) : new Date(value)
  const opts = typeof style === 'string' ? { dateStyle: DATE_STYLES[style] ?? 'medium' } : style
  return new Intl.DateTimeFormat(locale, { ...opts, timeZone: calendar ? 'UTC' : (pageData().timezone ?? 'UTC') }).format(date)
}

/** 135 → "2 hr 15 min" in the locale's words. */
export function formatDuration(minutes, locale = pageData().locale) {
  const h = Math.floor(minutes / 60)
  const m = minutes % 60
  const unit = (value, u) => new Intl.NumberFormat(locale, { style: 'unit', unit: u, unitDisplay: 'short' }).format(value)
  if (h && m) return `${unit(h, 'hour')} ${unit(m, 'minute')}`
  return h ? unit(h, 'hour') : unit(m, 'minute')
}

/**
 * Sends a form from an island, as the server expects: same-origin, Accept JSON. Resolves to
 * { ok, status, data, errors } where errors maps fields to translated messages (422), and follows a redirect.
 */
export async function send(url, { method = 'POST', body, headers = {} } = {}) {
  const isForm = body instanceof FormData || body instanceof URLSearchParams
  const res = await fetch(url, {
    method,
    credentials: 'same-origin',
    headers: { Accept: 'application/json', ...(isForm || body === undefined ? {} : { 'Content-Type': 'application/json' }), ...headers },
    body: isForm || body === undefined ? body : JSON.stringify(body),
  })
  if (res.redirected) {
    window.location.assign(res.url)
    return { ok: true, status: res.status, data: null, errors: {} }
  }
  const data = res.headers.get('Content-Type')?.includes('json') ? await res.json() : null
  return { ok: res.ok, status: res.status, data, errors: res.status === 422 ? (data?.errors ?? {}) : {} }
}
