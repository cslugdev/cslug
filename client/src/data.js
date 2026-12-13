// The page data the server writes once per page with islands (<script id="cslug-data">).
let cached

/** @returns {import('./index.d.ts').PageData} */
export function pageData() {
  if (cached) return cached
  const el = typeof document !== 'undefined' ? document.getElementById('cslug-data') : null
  cached = el ? JSON.parse(el.textContent || '{}') : {}
  cached.locale ??= 'en'
  cached.chain ??= [cached.locale]
  cached.messages ??= {}
  cached.islands ??= {}
  cached.shared ??= {}
  return cached
}

/** Data the app shares with every page (`app.Options.Shared`). */
export function sharedData(key) {
  return pageData().shared[key]
}

/** Tests: forget the cached page data. */
export function resetPageData(data) {
  cached = data
}
