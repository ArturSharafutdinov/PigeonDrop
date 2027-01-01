// What the lab assumes about PigeonDrop and about the watches, checked against the repository.

import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { app } from '../apps/pigeondrop/index.mjs'
import { createServer } from '../apps/pigeondrop/server.mjs'
import catalog from '../platforms/zepp/models.json' with { type: 'json' }

const lab = path.join(import.meta.dirname, '..')

test('every text a scenario names exists in every language', () => {
  const source = fs.readFileSync(path.join(lab, 'apps/pigeondrop/scenarios.mjs'), 'utf8')
  const keys = new Set([...source.matchAll(/'((?:main|settings|connection|pair|list|link|storage)\.[a-z_.]+)'/g)].map((m) => m[1]))
  for (const state of ['nearly_full', 'full']) keys.add(`storage.${state}.title`)
  assert.ok(keys.size > 25)
  for (const language of app.languages) for (const key of keys) assert.notEqual(app.text(language, key), key, `${language} ${key}`)
})

test('texts are filled in like the app does it', () => {
  assert.equal(app.text('en', 'main.queued', { pending: 2 }), 'Queued: 2')
  assert.equal(app.text('en', 'main.queued'), 'Queued: ')
})

test('the scenarios have different ids, and the first language runs all of them', () => {
  const ids = app.scenarios.map((s) => s.id)
  assert.equal(new Set(ids).size, ids.length)
  assert.equal(app.languages[0], 'en')
})

test('the models: pinned images, known keys, and every one is a watch the app is built for', () => {
  for (const model of catalog.models) {
    assert.match(model.image.sha256, /^[0-9a-f]{64}$/, model.id)
    assert.ok(model.image.url.startsWith('https://') && model.image.size > 1e8, model.id)
    assert.ok(model.keys.length === 2 || model.keys.length === 4, model.id)
    assert.ok([466, 480].includes(model.screen) && model.deviceSources.length > 0, model.id)
  }
  const kind = (m) => `${m.screen} px, ${m.keys.length} keys`
  const all = new Set(catalog.models.map(kind))
  assert.deepEqual(new Set(catalog.models.filter((m) => m.quick).map(kind)), all, 'the quick set has every kind of watch')
})

test('the stand-in server keeps to docs/api.md', async () => {
  const server = createServer()
  const call = async (method, url, body, token) => {
    const { status, body: text } = await server.fetch({ url: 'https://x.example' + url, method, headers: token ? { Authorization: 'Bearer ' + token } : {}, body: body && JSON.stringify(body) })
    return { status, ...JSON.parse(text) }
  }
  const { deviceCode } = await call('POST', '/v1/device/code', {})
  assert.equal((await call('POST', '/v1/device/token', { deviceCode })).status, 'pending')
  server.approved = true
  const { deviceToken } = await call('POST', '/v1/device/token', { deviceCode })
  const message = { messageId: 'm1', audio: Buffer.from('sound').toString('base64') }
  assert.equal((await call('POST', '/v1/messages', message, 'wrong')).status, 401)
  assert.equal((await call('POST', '/v1/messages', {}, deviceToken)).status, 400, 'how the connection check learns that the token is good')
  assert.equal((await call('POST', '/v1/messages', message, deviceToken)).duplicate, false)
  assert.equal((await call('POST', '/v1/messages', message, deviceToken)).duplicate, true)
  assert.deepEqual([server.messages.size, server.repeats, String(server.messages.get('m1'))], [1, 1, 'sound'])
  server.revoked = true
  assert.equal((await call('POST', '/v1/messages', message, deviceToken)).status, 401)
  server.offline = true
  await assert.rejects(call('GET', '/healthz'))
})
