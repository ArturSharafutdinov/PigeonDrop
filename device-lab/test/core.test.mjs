// The lab's own logic, on a made-up platform: no emulator is needed.

import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { test } from 'node:test'
import zlib from 'node:zlib'
import { decodePpm, difference, encodePng, lightReach } from '../core/image.mjs'
import { findings, makeReport, summarize, writeReport } from '../core/report.mjs'
import { plan, runAll } from '../core/runner.mjs'

const picture = (width, height, lit = []) => {
  const pixels = Buffer.alloc(width * height * 3)
  for (const [x, y] of lit) pixels.fill(255, (y * width + x) * 3, (y * width + x) * 3 + 3)
  return { width, height, pixels }
}

test('a PPM with rows padded to 4 bytes is read without a slant', () => {
  const row = (...v) => [...v, 0, 0] // 2 pixels are 6 bytes, padded to 8
  const file = Buffer.concat([Buffer.from('P6\n2 2\n255\n'), Buffer.from([...row(1, 2, 3, 4, 5, 6), ...row(7, 8, 9, 10, 11, 12)])])
  const image = decodePpm(file)
  assert.deepEqual([image.width, image.height, [...image.pixels]], [2, 2, [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]])
})

test('the PNG holds the picture', () => {
  const png = encodePng(picture(3, 2, [[1, 1]]))
  assert.equal(png.subarray(1, 4).toString(), 'PNG')
  const at = png.indexOf('IDAT')
  const rows = zlib.inflateSync(png.subarray(at + 4, at + 4 + png.readUInt32BE(at - 4)))
  assert.equal(rows.length, 2 * (1 + 9))
  assert.deepEqual([...rows.subarray(10 + 1 + 3, 10 + 1 + 6)], [255, 255, 255])
})

test('the reach of light is measured from the centre, in the design grid', () => {
  const at = (screen, x, y) => lightReach(picture(screen, screen, [[x, y]]), 480).radius
  assert.ok(Math.abs(at(480, 240, 10) - 230) < 1.5)
  assert.ok(Math.abs(at(240, 120, 5) - 230) < 2.5, 'a smaller screen is scaled up')
  assert.equal(lightReach(picture(480, 480), 480).radius, 0, 'a black screen')
})

test('the difference of two pictures is the share of changed pixels', () => {
  assert.equal(difference(picture(10, 10), picture(10, 10)), 0)
  assert.equal(difference(picture(10, 10), picture(10, 10, [[3, 3]])), 0.01)
})

// --- the runner ---

const models = [
  { id: 'two', name: 'Two', screen: 480, keys: ['home', 'shortcut'] },
  { id: 'four', name: 'Four', screen: 480, keys: ['up'] },
]
function world(scenarios) {
  const seen = { started: 0, stopped: 0, resets: [] }
  const platform = {
    name: 'made-up',
    notCovered: ['touch'],
    withoutImage: [{ name: 'Three', reason: 'no image' }],
    createWatch: () => ({
      grid: 480,
      start: async () => void seen.started++,
      stop: async () => void seen.stopped++,
      reset: async (options) => void seen.resets.push(options),
      openApp: async () => {},
      connectPhone: async () => {},
      screen: () => ({ page: 'main', widgets: [] }),
      screenshot: async () => picture(480, 480),
      lines: () => ['a log line'],
      errors: () => seen.errors ?? [],
      fault: () => seen.fault?.() ?? null,
    }),
  }
  const app = { name: 'App', version: '1', appId: 1, languages: ['en', 'ru'], safeRadius: 230, scenarios, text: (_, key) => key, createServer: () => ({}) }
  return { seen, platform, app }
}
const run = async ({ platform, app }, filter) => {
  const out = fs.mkdtempSync(path.join(os.tmpdir(), 'lab-'))
  return { out, runs: await runAll({ platform, app, models: [models[0]], packages: {}, out, jobs: 2, filter, log: () => {} }) }
}

test('the plan: other languages only for the scenarios that ask for it, keys only where there are any', () => {
  const { app } = world([{ id: 'a' }, { id: 'b', languages: 'all' }, { id: 'c', needsKey: 'shortcut' }])
  const ids = (model, filter) => plan(app, model, filter).map((p) => `${p.language}-${p.scenario.id}`)
  assert.deepEqual(ids(models[0]), ['en-a', 'en-b', 'en-c', 'ru-b'])
  assert.deepEqual(ids(models[1]), ['en-a', 'en-b', 'ru-b'])
  assert.deepEqual(ids(models[0], { languages: ['ru'] }), ['ru-b'])
  assert.deepEqual(ids(models[0], { only: ['c'] }), ['en-c'])
})

test('a failed check is the result: it is never run again until it passes', async () => {
  let times = 0
  const w = world([{ id: 'a', run: async (s) => void s.check('works', ++times > 1, { expected: 1, actual: 2 }) }])
  const { runs } = await run(w)
  assert.deepEqual([times, runs[0].status, runs[0].attempt], [1, 'fail', 1])
  assert.ok(runs[0].log, 'the log is kept')
})

test('an error of the lab gets a new watch, and is an error when it stays', async () => {
  let times = 0
  const once = world([{ id: 'a', run: async () => { if (++times === 1) throw new Error('stuck') } }])
  let { runs } = await run(once)
  assert.deepEqual([runs[0].status, runs[0].attempt, once.seen.started, once.seen.stopped], ['pass', 2, 2, 2])
  const always = world([{ id: 'a', run: async () => { throw new Error('stuck') } }, { id: 'b', run: async () => {} }])
  ;({ runs } = await run(always))
  assert.deepEqual(runs.map((r) => r.status), ['error', 'pass'])
  assert.match(runs[0].error, /stuck/)
})

test('a failure on a broken watch is repeated and the reason is kept; a pass on one counts', async () => {
  let times = 0
  const w = world([{ id: 'a', run: async (s) => void s.check('sent', ++times > 1) }])
  w.seen.fault = () => 'the link broke'
  const { runs } = await run(w)
  assert.deepEqual([runs[0].status, runs[0].attempt, runs[0].retries], ['pass', 2, ['Error: the link broke']])
  const stays = world([{ id: 'a', run: async (s) => void s.check('sent', false) }])
  stays.seen.fault = () => 'the link broke'
  assert.equal((await run(stays)).runs[0].status, 'error', 'never a pass, never the app\'s fault')
})

test('a must() ends the scenario as a failure of the app, with a picture', async () => {
  const w = world([{ id: 'a', run: async (s) => { s.must('has a button', false); s.check('later', true) } }])
  const { runs, out } = await run(w)
  assert.equal(runs[0].status, 'fail')
  assert.ok(!runs[0].checks.some((c) => c.id === 'later'))
  assert.ok(fs.existsSync(path.join(out, runs[0].screenshots[0].file)))
})

test('an uncaught error in the app fails a scenario that went well otherwise', async () => {
  const w = world([{ id: 'a', run: async () => {} }])
  w.seen.errors = ['TypeError: x is not a function']
  assert.equal((await run(w)).runs[0].status, 'fail')
})

// --- the report ---

const failed = (model, language, actual) => ({
  ...{ model, language, scenario: 's', title: 'S', status: 'fail', seconds: 1, steps: ['one', 'two'], screenshots: [{ name: 'x', file: 'x.png', step: 1 }] },
  checks: [{ id: 'fits', status: 'fail', step: 1, expected: '<230', actual }, { id: 'fine', status: 'pass', step: 2 }],
})

test('one finding for a problem seen on many watches, with an id that does not depend on them', () => {
  const both = findings([failed('two', 'en', '231'), failed('four', 'ru', '238')])
  assert.equal(both.length, 1)
  assert.deepEqual(both[0].seen.map((s) => [s.model, s.language, s.actual, s.screenshot]), [['two', 'en', '231', 'x.png'], ['four', 'ru', '238', 'x.png']])
  assert.deepEqual(both[0].steps, ['one'])
  assert.equal(findings([failed('four', 'en', '250')])[0].id, both[0].id)
})

test('the summary never calls a run passed when something was not checked', () => {
  const of = (...statuses) => summarize(statuses.map((status) => ({ status }))).status
  assert.equal(of('pass', 'pass'), 'pass')
  assert.equal(of('pass', 'error'), 'error')
  assert.equal(of('pass', 'error', 'fail'), 'fail')
  assert.equal(of(), 'error')
})

test('the report says what was not covered, and its page shows texts of the app as text', () => {
  const { app, platform } = world([])
  const out = fs.mkdtempSync(path.join(os.tmpdir(), 'lab-'))
  const report = makeReport({ app, platform, models, runs: [failed('two', 'en', '<script>alert(1)</script>')], commit: { commit: 'abc', modified: false }, sourceHash: 'h', startedAt: new Date(), complete: false })
  writeReport(report, out)
  assert.deepEqual(report.notCovered, ['touch', 'Three: no image'])
  assert.equal(JSON.parse(fs.readFileSync(path.join(out, 'report.json'), 'utf8')).schemaVersion, 1)
  const html = fs.readFileSync(path.join(out, 'index.html'), 'utf8')
  assert.ok(!html.includes('<script>alert'))
  assert.ok(html.includes('Not the full set of checks'))
})
