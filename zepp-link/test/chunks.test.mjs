import test from 'node:test'
import assert from 'node:assert/strict'
import { load } from './helpers/load.mjs'

const { createChunkAssembler } = await load('side/chunks.js')
const chunk = (o) => ({ fileName: 'a.opus', uploadId: 'u1', index: 0, total: 3, data: 'AAAA', deviceToken: 't', ...o })

test('bad chunks are refused with bad chunk', () => {
  const a = createChunkAssembler()
  for (const bad of [null, {}, chunk({ fileName: '' }), chunk({ uploadId: 1 }), chunk({ index: -1 }), chunk({ index: 3 }), chunk({ total: 0 }), chunk({ data: '' }), chunk({ deviceToken: '' }), chunk({ index: 1.5 })]) {
    assert.deepEqual(a.accept(bad), { reply: { ok: false, error: 'bad chunk' } })
  }
})

test('chunks in order: acknowledged one by one, the last completes with the joined base64', () => {
  const a = createChunkAssembler()
  assert.deepEqual(a.accept(chunk({ index: 0, data: 'AAAA' })), { reply: { ok: true, done: false, received: 1 } })
  assert.deepEqual(a.accept(chunk({ index: 1, data: 'BBBB' })), { reply: { ok: true, done: false, received: 2 } })
  assert.deepEqual(a.accept(chunk({ index: 2, data: 'CC==' })), { complete: { fileName: 'a.opus', base64: 'AAAABBBBCC==', deviceToken: 't' } })
})

test('a repeated chunk is not counted twice', () => {
  const a = createChunkAssembler()
  a.accept(chunk({ index: 0 }))
  assert.equal(a.accept(chunk({ index: 1 })).reply.received, 2)
  assert.equal(a.accept(chunk({ index: 1 })).reply.received, 2)
})

test('a lost transfer is answered with restart (no chunk 0, another upload id, another total, after clear)', () => {
  const a = createChunkAssembler()
  assert.equal(a.accept(chunk({ index: 1 })).reply.restart, true)
  a.accept(chunk({ index: 0 }))
  assert.equal(a.accept(chunk({ index: 1, uploadId: 'other' })).reply.restart, true)
  assert.equal(a.accept(chunk({ index: 1, total: 4 })).reply.restart, true)
  a.accept(chunk({ index: 0 }))
  a.clear()
  assert.equal(a.accept(chunk({ index: 1 })).reply.restart, true)
})

test('a last chunk with a gap is answered with restart and the transfer is forgotten', () => {
  const a = createChunkAssembler()
  a.accept(chunk({ index: 0 }))
  assert.deepEqual(a.accept(chunk({ index: 2 })), { reply: { ok: false, restart: true, error: 'incomplete upload' } })
  assert.equal(a.accept(chunk({ index: 1 })).reply.restart, true)
})

test('chunk 0 starts over and replaces leftovers; a single-chunk file completes at once', () => {
  const a = createChunkAssembler()
  a.accept(chunk({ index: 0, data: 'OLD0' }))
  a.accept(chunk({ index: 0, uploadId: 'u2', data: 'NEW0' }))
  a.accept(chunk({ index: 1, uploadId: 'u2', data: 'NEW1' }))
  assert.equal(a.accept(chunk({ index: 2, uploadId: 'u2', data: 'NEW2' })).complete.base64, 'NEW0NEW1NEW2')
  assert.equal(a.accept(chunk({ index: 0, total: 1, fileName: 'b' })).complete.base64, 'AAAA')
})

test('a partial transfer older than the time to live is dropped', () => {
  const a = createChunkAssembler({ ttlMs: 1000 })
  const real = Date.now
  let now = 1_000_000
  Date.now = () => now
  try {
    a.accept(chunk({ index: 0 }))
    now += 1001
    a.accept(chunk({ index: 0, fileName: 'other' })) // any chunk sweeps the stale ones
    assert.equal(a.accept(chunk({ index: 1 })).reply.restart, true)
  } finally {
    Date.now = real
  }
})
