// The two ends of the lab's log messages: the shim inside the app writes, the lab reads.

import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { reportReader } from '../platforms/zepp/reports.mjs'

const shim = fs.readFileSync(path.join(import.meta.dirname, '../platforms/zepp/shims/log.js'), 'utf8')
const { report } = await import('data:text/javascript,' + encodeURIComponent(shim))

function written(type, data) {
  const lines = []
  const log = console.log
  console.log = (line) => lines.push(`1/1 [0]12:00:00.000 I/quickjs-libc SBEngine: ${line} `.slice(0, 245)) // as the watch's log does
  try {
    report(type, data)
  } finally {
    console.log = log
  }
  return lines
}
const read = (lines) => lines.map(reportReader()).filter(Boolean)

test('a message of any length and language comes out as it went in', () => {
  const words = Array.from({ length: 160 }, (_, i) => 'x'.repeat(i) + ' y z '.repeat(40)) // a cut before and after every space
  for (const text of [...words, 'Sent', 'a  b '.repeat(99), '\u00e4\u0416\n"|"\\'.repeat(60), '']) {
    assert.deepEqual(read(written('widget', { text })), [{ type: 'widget', text }])
  }
})

test('other lines and unfinished ones are not messages', () => {
  assert.deepEqual(read(['I/quickjs-libc SBEngine: LABEL {"a":1}', 'LAB {"type":"wid', '']), [])
  const long = written('widget', { text: 'x'.repeat(400) })
  assert.deepEqual(read(long.slice(0, -1)), [], 'the last piece has not come yet')
})
