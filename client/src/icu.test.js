import assert from 'node:assert/strict'
import { test } from 'node:test'
import { formatIcu } from './icu.js'

test('formats like the Go server', () => {
  const days = '{count, plural, =0 {no days} one {# day} other {# days}}'
  assert.equal(formatIcu(days, { count: 0 }), 'no days')
  assert.equal(formatIcu(days, { count: 1 }), '1 day')
  assert.equal(formatIcu(days, { count: 1200 }), '1,200 days')
  assert.equal(formatIcu('{count, plural, one {# день} few {# дня} many {# дней} other {# дня}}', { count: 21 }, 'ru'), '21 день')
  assert.equal(formatIcu('{count, plural, one {# день} few {# дня} many {# дней} other {# дня}}', { count: 5 }, 'ru'), '5 дней')
  assert.equal(formatIcu('{unit, select, night {per night} other {per day}}', { unit: 'night' }), 'per night')
  assert.equal(formatIcu('{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}', { n: 22 }), '22nd')
  assert.equal(formatIcu("Use '{name}' literally, it''s fine"), "Use {name} literally, it's fine")
  assert.equal(formatIcu('Hello {name}', {}), 'Hello {name}')
})
