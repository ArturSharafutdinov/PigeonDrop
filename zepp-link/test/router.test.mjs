import test from 'node:test'
import assert from 'node:assert/strict'
import { load } from './helpers/load.mjs'

const { serveRequests } = await load('side/router.js')

function setup(handlers) {
  let listener
  const mb = { listen() { mb.listening = true }, on(name, fn) { assert.equal(name, 'request'); listener = fn }, buf2Json: (x) => x }
  serveRequests(mb, handlers)
  return async (payload) => {
    let out
    await new Promise((resolve) => { listener({ request: { payload }, response: (r) => { out = r; resolve() } }) })
    return out.data
  }
}

test('ping is answered by the router itself', async () => {
  const ask = setup({})
  assert.deepEqual(await ask({ type: 'ping' }), { ok: true })
})

test('a handler gets the payload and its result is the reply', async () => {
  const ask = setup({ echo: (p) => Promise.resolve({ ok: true, got: p.x }) })
  assert.deepEqual(await ask({ type: 'echo', x: 5 }), { ok: true, got: 5 })
})

test('unknown types, rejections and throws are answered with ok:false', async () => {
  const log = console.log; console.log = () => {}
  try {
    const ask = setup({ bad: () => Promise.reject('nope'), boom: () => { throw new Error('boom') } })
    assert.deepEqual(await ask({ type: 'zzz' }), { ok: false, error: 'unknown request type: zzz' })
    assert.deepEqual(await ask({ type: 'bad' }), { ok: false, error: 'nope' })
    assert.deepEqual(await ask({ type: 'boom' }), { ok: false, error: 'Error: boom' })
    assert.deepEqual(await ask({ type: 'toString' }), { ok: false, error: 'unknown request type: toString' })
  } finally { console.log = log }
})
