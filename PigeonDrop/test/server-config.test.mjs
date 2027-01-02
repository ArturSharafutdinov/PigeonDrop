// app-side/serverConfig.js: what the phone hands the watch when the person asks for the address and token they
// entered in the Settings App.

import { generate, fileUrl } from './helpers/load.mjs'

let failures = 0
const ok = (cond, msg) => { console.log((cond ? '  ok   ' : '  FAIL ') + msg); if (!cond) failures++ }
const { getServerConfig } = await import(fileUrl(generate('app-side/serverConfig.js', { '../../zepp-link/device/serverUrl': generate('../zepp-link/device/serverUrl.js', {}), '../../zepp-link/side/timeout': generate('../zepp-link/side/timeout.js', {}) })))
let stored = {}
globalThis.settings = { settingsStorage: { getItem: (key) => (key in stored ? stored[key] : undefined) } }
const ask = (values) => { stored = values; return getServerConfig() }

console.log('1. nothing entered')
for (const [label, values] of [['no fields', {}], ['empty fields', { serverUrl: '', serverToken: '' }], ['blanks', { serverUrl: '  ', serverToken: '\n' }]]) {
  const r = ask(values); ok(r.ok === true && r.configured === false && !('token' in r), label + ' -> not configured')
}

console.log('2. both entered and usable')
{ let r = ask({ serverUrl: 'https://my.server.example', serverToken: 'tok_123' })
  ok(r.ok === true && r.configured === true && r.serverUrl === 'https://my.server.example' && r.token === 'tok_123', 'the address and the token are handed over -> ' + JSON.stringify(r).replace('tok_123', '<token>'))
  r = ask({ serverUrl: ' HTTPS://My.Server.example:8443/drop/ ', serverToken: ' tok_123\n' })
  ok(r.configured === true && r.serverUrl === 'https://my.server.example:8443/drop' && r.token === 'tok_123', 'pasted text is trimmed and the address is in its normal form') }

console.log('3. something entered but not usable: said so, nothing handed over')
for (const [label, values, code] of [
  ['http', { serverUrl: 'http://my.server.example', serverToken: 'tok' }, 'invalid_url'],
  ['no scheme', { serverUrl: 'my.server.example', serverToken: 'tok' }, 'invalid_url'],
  ['a login in the address', { serverUrl: 'https://u:p@my.server.example', serverToken: 'tok' }, 'invalid_url'],
  ['an address but no token', { serverUrl: 'https://my.server.example', serverToken: '' }, 'invalid_token'],
  ['a token but no address', { serverToken: 'tok' }, 'invalid_url'],
  ['a token with a space inside', { serverUrl: 'https://my.server.example', serverToken: 'to ken' }, 'invalid_token'],
  ['a token of 257 characters', { serverUrl: 'https://my.server.example', serverToken: 'a'.repeat(257) }, 'invalid_token'],
]) {
  const r = ask(values); ok(r.ok === false && r.code === code && !('serverUrl' in r) && !('token' in r), label + ' -> ' + code)
}

console.log('4. a phone where the storage cannot be read')
{ globalThis.settings = { settingsStorage: { getItem: () => { throw new Error('no storage') } } }
  let r = getServerConfig(); ok(r.ok === true && r.configured === false, 'a throwing storage means nothing entered')
  delete globalThis.settings
  r = getServerConfig(); ok(r.ok === true && r.configured === false, '...and so does a missing one') }

console.log('5. a pasted setup link: its code is exchanged for the token')
{ const calls = []
  let respond
  globalThis.settings = { settingsStorage: { getItem: (key) => stored[key], setItem: (key, value) => { stored[key] = value } } }
  globalThis.fetch = (request) => { calls.push(request); return respond() }
  const entered = { serverUrl: 'https://my.server.example', setupCode: 'one-time', serverToken: '' }
  respond = () => Promise.resolve({ status: 200, body: { access_token: 'tok_9', token_type: 'Bearer' } })
  let r = await ask({ ...entered })
  ok(r.configured === true && r.serverUrl === 'https://my.server.example' && r.token === 'tok_9' && stored.serverToken === 'tok_9' && stored.setupCode === '', 'the token is handed over and kept, the code is gone')
  ok(calls.length === 1 && calls[0].url === 'https://my.server.example/connect/token' && calls[0].method === 'POST' && JSON.parse(calls[0].body).grant_type === 'setup_code' && JSON.parse(calls[0].body).code === 'one-time', 'asked of that server')
  r = await getServerConfig(); ok(r.token === 'tok_9' && calls.length === 1, 'asking again (the reply was lost) does not use the link twice')
  respond = () => Promise.resolve({ status: 400, body: '{"error":"invalid_grant"}' })
  r = await ask({ ...entered }); ok(r.code === 'link_expired' && !('token' in r) && !stored.serverToken, 'a used or old link -> link_expired')
  respond = () => Promise.resolve({ status: 500, body: { error: 'broken' } })
  r = await ask({ ...entered }); ok(r.code === 'no_server' && stored.setupCode === 'one-time', 'a server that is broken does not use up the link')
  respond = () => Promise.reject(new Error('offline'))
  r = await ask({ ...entered }); ok(r.code === 'no_server' && stored.setupCode === 'one-time', 'no connection -> no_server, and the link can still be used')
  respond = () => { stored = { serverUrl: 'https://other.example', setupCode: 'other', serverToken: '' }; return Promise.resolve({ status: 200, body: { access_token: 'tok_9' } }) }
  r = await ask({ ...entered }); ok(r.ok === false && stored.serverToken === '', 'another server entered meanwhile does not get this token') }

process.exit(failures ? 1 : 0)
