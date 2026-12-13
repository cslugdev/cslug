// The ICU MessageFormat subset cslug's server formats (Go: i18n package), so islands and pages agree:
// {arg}, {n, plural, =0 {…} one {…} other {…}} with #, {n, selectordinal, …}, {x, select, a {…} other {…}},
// and ICU quoting ('{' literal, '' for a quote).

const cache = new Map()

/** Formats `message` with `params` in `locale`. */
export function formatIcu(message, params = {}, locale = 'en') {
  let parsed = cache.get(message)
  if (!parsed) {
    try {
      parsed = parse(message)
    } catch {
      return message
    }
    cache.set(message, parsed)
  }
  return render(parsed, params, locale, null)
}

function parse(s) {
  let i = 0
  const message = (nested, inPlural) => {
    const parts = []
    let buf = ''
    const flush = () => {
      if (buf) parts.push(buf)
      buf = ''
    }
    while (i < s.length) {
      const c = s[i]
      if (c === "'") {
        if (s[i + 1] === "'") {
          buf += "'"
          i += 2
          continue
        }
        if (s[i + 1] === '{' || s[i + 1] === '}' || (inPlural && s[i + 1] === '#')) {
          const end = s.indexOf("'", i + 1)
          if (end < 0) {
            buf += s.slice(i + 1)
            i = s.length
            continue
          }
          buf += s.slice(i + 1, end).replaceAll("''", "'")
          i = end + 1
          continue
        }
        buf += c
        i++
      } else if (c === '{') {
        flush()
        parts.push(placeholder())
      } else if (c === '}') {
        if (!nested) throw new Error('unbalanced }')
        flush()
        return parts
      } else if (c === '#' && inPlural) {
        flush()
        parts.push({ pound: true })
        i++
      } else {
        buf += c
        i++
      }
    }
    if (nested) throw new Error('missing }')
    flush()
    return parts
  }
  const space = () => {
    while (i < s.length && /\s/.test(s[i])) i++
  }
  const word = () => {
    space()
    const start = i
    while (i < s.length && !/[\s,{}]/.test(s[i])) i++
    return s.slice(start, i)
  }
  const placeholder = () => {
    i++
    const name = word()
    space()
    if (s[i] === '}') {
      i++
      return { arg: name }
    }
    if (s[i] !== ',') throw new Error(`expected , after ${name}`)
    i++
    const kind = word()
    space()
    if (!['plural', 'selectordinal', 'select'].includes(kind)) {
      let depth = 1
      while (i < s.length && depth > 0) {
        if (s[i] === '{') depth++
        else if (s[i] === '}') depth--
        i++
      }
      return { arg: name }
    }
    if (s[i] !== ',') throw new Error(`expected , after ${kind}`)
    i++
    const choice = { name, kind, offset: 0, options: {} }
    for (;;) {
      space()
      if (i >= s.length) throw new Error('missing }')
      if (s[i] === '}') {
        i++
        break
      }
      const key = word()
      if (key.startsWith('offset:')) {
        choice.offset = Number(key.slice(7))
        continue
      }
      space()
      if (!key || s[i] !== '{') throw new Error(`expected {…} after ${key}`)
      i++
      choice.options[key] = message(true, kind !== 'select')
      i++
    }
    if (!choice.options.other) throw new Error(`${name} needs an other option`)
    return choice
  }
  const out = message(false, false)
  return out
}

function number(n, locale) {
  return new Intl.NumberFormat(locale, { maximumFractionDigits: 3 }).format(n)
}

function render(parts, params, locale, n) {
  let out = ''
  for (const p of parts) {
    if (typeof p === 'string') out += p
    else if (p.pound) out += n === null ? '' : number(n, locale)
    else if (p.arg !== undefined) {
      const v = params[p.arg]
      out += v === undefined || v === null ? `{${p.arg}}` : typeof v === 'number' ? number(v, locale) : String(v)
    } else {
      const v = params[p.name]
      if (p.kind === 'select') {
        out += render(p.options[String(v)] ?? p.options.other, params, locale, null)
        continue
      }
      const num = Number(v)
      if (v === undefined || v === null || Number.isNaN(num)) {
        out += render(p.options.other, params, locale, null)
        continue
      }
      const shown = num - p.offset
      const exact = p.options[`=${num}`]
      if (exact) {
        out += render(exact, params, locale, shown)
        continue
      }
      const form = new Intl.PluralRules(locale, { type: p.kind === 'selectordinal' ? 'ordinal' : 'cardinal' }).select(shown)
      out += render(p.options[form] ?? p.options.other, params, locale, shown)
    }
  }
  return out
}
