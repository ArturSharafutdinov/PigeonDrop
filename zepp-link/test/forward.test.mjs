import test from 'node:test'
import assert from 'node:assert/strict'
import { load, generate } from './helpers/load.mjs'

const TIMEOUT = generate('side/timeout.js', {})
const { callServer, SERVER_TIMEOUT_MS } = await load('side/forward.js', { './timeout': TIMEOUT })
const CODES = { unauthorized: 'unauthorized', payload_too_large: 'fileError', too_many_attempts: 'rateLimited' }
const answer = (status, body) => { globalThis.fetch = async () => ({ status, body }) }
const call = () => callServer({ url: 'https://x', method: 'POST' }, { codes: CODES, timeoutMs: 50 })

test('the default deadline is 30 s', () => assert.equal(SERVER_TIMEOUT_MS, 30000))

test('statuses are told apart before the body is read', async () => {
  answer(401, '<html>')
  assert.deepEqual(await call(), { ok: false, unauthorized: true, error: 'server: device is not paired' })
  answer(413, '<html>')
  assert.equal((await call()).fileError, true)
  answer(429, '<html>')
  assert.equal((await call()).rateLimited, true)
  for (const s of [502, 503, 504]) { answer(s, '<html>'); assert.deepEqual(await call(), { ok: false, noServer: true, error: 'server: HTTP ' + s }) }
})

test('a body that is not JSON is a plain failure', async () => {
  answer(200, 'oops')
  assert.deepEqual(await call(), { ok: false, error: 'server: HTTP 200, not JSON' })
})

test('the server\'s own codes are mapped with the table the app passes; unknown codes pass through', async () => {
  answer(400, JSON.stringify({ ok: false, code: 'unauthorized' }))
  assert.equal((await call()).unauthorized, true)
  answer(400, JSON.stringify({ ok: false, code: 'payload_too_large' }))
  assert.equal((await call()).fileError, true)
  answer(400, JSON.stringify({ ok: false, code: 'too_many_attempts' }))
  assert.equal((await call()).rateLimited, true)
  answer(400, JSON.stringify({ ok: false, code: 'weird', error: 'e' }))
  assert.deepEqual(await call(), { ok: true, status: 400, data: { ok: false, code: 'weird', error: 'e' } })
  answer(200, JSON.stringify({ ok: false, code: 'unauthorized' }))
  assert.equal((await callServer({ url: 'x' }, {})).ok, true) // no table: nothing is mapped
})

test('an object body is accepted as it is', async () => {
  answer(200, { ok: true, id: 7 })
  assert.deepEqual(await call(), { ok: true, status: 200, data: { ok: true, id: 7 } })
})

test('no connection and no answer in time are noServer', async () => {
  globalThis.fetch = async () => { throw new Error('offline') }
  assert.deepEqual(await call(), { ok: false, noServer: true, error: 'server: offline' })
  globalThis.fetch = () => new Promise(() => {})
  const r = await call()
  assert.equal(r.noServer, true)
  assert.match(r.error, /no answer in/)
})
