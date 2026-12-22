import test from 'node:test'
import assert from 'node:assert/strict'
import { load, stubPath, fileUrl } from './helpers/load.mjs'
import { ctl as fs, openCount } from './stubs/fs.mjs'
import { ctl as dev } from './stubs/device.mjs'

const S = await load('device/chunkSender.js', { '@zos/fs': stubPath('fs.mjs'), './device': stubPath('device.mjs') })
const { CHUNK_BYTES, sendFile, sendFileWithRestart, pingPhone, linkKind, LINK_PHONE, LINK_SERVER } = S

// the stub modules are imported by file URL inside the generated module; make sure tests share the same instances
void fileUrl

const realSetTimeout = globalThis.setTimeout
globalThis.setTimeout = (fn) => realSetTimeout(fn, 0) // collapse retry delays

function phone(handler) {
  const sent = []
  return { sent, request: async (message, opts) => { sent.push({ message, opts }); return handler(message, sent.length) } }
}
const bytes = (n) => Uint8Array.from({ length: n }, (_, i) => i % 251)
const ok = (m, i) => ({ ok: true, done: m.index === m.total - 1 })

function reset() {
  fs.files = {}; fs.failOpen = false; fs.failStat = false; fs.shortRead = false
  dev.token = 'tok'; dev.serverUrl = null
}

test('chunks are a multiple of 3 bytes (the base64 of the pieces must join)', () => assert.equal(CHUNK_BYTES % 3, 0))

test('a file goes out in numbered chunks, one request each, and the base64 of the pieces is the base64 of the file', async () => {
  reset()
  const size = CHUNK_BYTES * 2 + 100
  fs.files['f.opus'] = bytes(size)
  const p = phone(ok)
  const seen = []
  const reply = await sendFile({ messageBuilder: p, fileName: 'f.opus', path: 'f.opus', onChunk: (i, t) => seen.push([i, t]) })
  assert.equal(reply.done, true)
  assert.deepEqual(seen, [[0, 3], [1, 3], [2, 3]])
  assert.equal(p.sent.length, 3)
  assert.deepEqual(p.sent.map((s) => s.message.index), [0, 1, 2])
  assert.ok(p.sent.every((s) => s.message.type === 'uploadChunk' && s.message.fileName === 'f.opus' && s.message.total === 3 && s.message.deviceToken === 'tok'))
  assert.equal(new Set(p.sent.map((s) => s.message.uploadId)).size, 1)
  assert.ok(!('serverUrl' in p.sent[0].message))
  assert.equal(p.sent.map((s) => s.message.data).join(''), Buffer.from(bytes(size)).toString('base64'))
  assert.equal(p.sent[0].opts.timeout, 30000)
  assert.equal(p.sent[2].opts.timeout, 60000) // the last reply carries the server's answer
  assert.equal(openCount(), 0) // descriptors are closed as closeSync({ fd })
})

test('a watch set up for its own server names it in every chunk', async () => {
  reset(); dev.serverUrl = 'https://own.example'
  fs.files['f'] = bytes(10)
  const p = phone(ok)
  await sendFile({ messageBuilder: p, fileName: 'f', path: 'f' })
  assert.equal(p.sent[0].message.serverUrl, 'https://own.example')
})

test('no token: nothing is sent and the error says unpaired', async () => {
  reset(); dev.token = null
  fs.files['f'] = bytes(10)
  const p = phone(ok)
  await assert.rejects(sendFile({ messageBuilder: p, fileName: 'f', path: 'f' }), (e) => e.unpaired === true)
  assert.equal(p.sent.length, 0)
})

test('an empty file is skipped; an unreadable one is the file\'s own problem', async () => {
  reset()
  fs.files['e'] = bytes(0)
  assert.deepEqual(await sendFile({ messageBuilder: phone(ok), fileName: 'e', path: 'e' }), { skip: true })
  fs.failStat = true; fs.files['f'] = bytes(5)
  await assert.rejects(sendFile({ messageBuilder: phone(ok), fileName: 'f', path: 'f' }), (e) => e.local === true)
  fs.failStat = false; fs.failOpen = true // falls back to reading the whole file
  assert.equal((await sendFile({ messageBuilder: phone(ok), fileName: 'f', path: 'f' })).done, true)
  fs.failOpen = false; fs.shortRead = true
  await assert.rejects(sendFile({ messageBuilder: phone(ok), fileName: 'f', path: 'f' }), (e) => e.local === true)
  assert.equal(openCount(), 0)
})

test('the reply flags become flags of the error', async () => {
  reset(); fs.files['f'] = bytes(10)
  const flags = { restart: 'restart', fileError: 'local', unauthorized: 'unauthorized', rateLimited: 'rateLimited', noServer: 'noServer' }
  for (const [reply, flag] of Object.entries(flags)) {
    await assert.rejects(sendFile({ messageBuilder: phone(() => ({ ok: false, [reply]: true, error: 'x' })), fileName: 'f', path: 'f' }), (e) => e[flag] === true && e.message === 'x')
  }
  await assert.rejects(sendFile({ messageBuilder: phone(() => ({ ok: true, done: false })), fileName: 'f', path: 'f' }), /did not confirm/)
  await assert.rejects(sendFile({ messageBuilder: phone(() => null), fileName: 'f', path: 'f' }), /rejected the chunk/)
})

test('a request that fails is tried again twice, then the phone is reported as not answering', async () => {
  reset(); fs.files['f'] = bytes(10)
  let calls = 0
  const mb = { request: async () => { calls++; throw new Error('timeout') } }
  await assert.rejects(sendFile({ messageBuilder: mb, fileName: 'f', path: 'f' }), (e) => e.noPhone === true && linkKind(e) === LINK_PHONE)
  assert.equal(calls, 3)
  calls = 0
  await sendFile({ messageBuilder: { request: async (m) => { calls++; if (calls < 3) throw new Error('blip'); return { ok: true, done: true } }, }, fileName: 'f', path: 'f' })
  assert.equal(calls, 3)
})

test('onActivity is called before every attempt', async () => {
  reset(); fs.files['f'] = bytes(CHUNK_BYTES + 1)
  let n = 0
  await sendFile({ messageBuilder: phone(ok), fileName: 'f', path: 'f', onActivity: () => n++ })
  assert.equal(n, 2)
})

test('restart: the file starts over under a new upload id, once', async () => {
  reset(); fs.files['f'] = bytes(CHUNK_BYTES * 2)
  const p = phone((m, count) => (count === 2 ? { ok: false, restart: true } : ok(m)))
  realSetTimeout(() => {}, 0)
  const reply = await sendFileWithRestart({ messageBuilder: p, fileName: 'f', path: 'f' }, 1)
  assert.equal(reply.done, true)
  assert.deepEqual(p.sent.map((s) => s.message.index), [0, 1, 0, 1])
  const alwaysRestart = phone(() => ({ ok: false, restart: true }))
  await assert.rejects(sendFileWithRestart({ messageBuilder: alwaysRestart, fileName: 'f', path: 'f' }, 1), (e) => e.restart === true)
  assert.equal(alwaysRestart.sent.length, 2)
})

test('ping: any reply is a yes, silence is a no after one retry', async () => {
  const p = phone(() => ({ ok: false, error: 'unknown request type: ping' }))
  await pingPhone(p)
  assert.deepEqual(p.sent[0].message, { type: 'ping' })
  assert.equal(p.sent[0].opts.timeout, 10000)
  let calls = 0
  await assert.rejects(pingPhone({ request: async () => { calls++; throw new Error('t') } }), (e) => e.noPhone === true)
  assert.equal(calls, 2)
})

test('linkKind', () => {
  assert.equal(linkKind({ noPhone: true }), LINK_PHONE)
  assert.equal(linkKind({ noServer: true }), LINK_SERVER)
  assert.equal(linkKind(new Error('x')), undefined)
  assert.equal(linkKind(null), undefined)
})
