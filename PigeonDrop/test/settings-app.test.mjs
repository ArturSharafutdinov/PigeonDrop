// setting/problems.js: what the Settings App tells the person about the address and token they typed.

import fs from 'node:fs'
import { generate, fileUrl } from './helpers/load.mjs'

let failures = 0
const ok = (cond, msg) => { console.log((cond ? '  ok   ' : '  FAIL ') + msg); if (!cond) failures++ }
const SERVER_URL = generate('../zepp-link/device/serverUrl.js', {})
const problems = await import(fileUrl(generate('setting/problems.js', { '../../zepp-link/device/serverUrl': SERVER_URL })))
const { isReady } = problems
// The .po tables of the form, read the way they are written: one msgid line and one msgstr line for each text.
const table = (locale) => Object.fromEntries([...fs.readFileSync(new URL('../setting/i18n/' + locale + '.po', import.meta.url), 'utf8').matchAll(/^msgid "(.*)"\r?\nmsgstr "(.*)"$/gm)].map((m) => [m[1], m[2]]))
const en = table('en-US'), ru = table('ru-RU')
// The sentence the person reads for a problem (the functions give its key); an unknown key would fail the checks below.
const sentence = (key) => (key === null ? null : en[key])
const addressProblem = (text) => sentence(problems.addressProblem(text)), tokenProblem = (text) => sentence(problems.tokenProblem(text))
const { normalizeServerUrl } = await import(fileUrl(SERVER_URL))

console.log('1. the address')
ok(addressProblem('') === null && addressProblem('   ') === null && addressProblem(undefined) === null, 'nobody is told off before they have typed')
ok(addressProblem('https://my.server.example') === null && addressProblem(' https://my.server.example:8443/drop/ ') === null, 'a good address (trimmed) has no problem')
ok(/https:\/\//.test(addressProblem('http://my.server.example')) && /https:\/\//.test(addressProblem('my.server.example')), 'http and a missing scheme: asks for https://')
ok(/user name or password/.test(addressProblem('https://u:p@my.server.example')), 'a login in the address')
ok(/\?/.test(addressProblem('https://my.server.example?x=1')) && /#/.test(addressProblem('https://my.server.example#x')), 'a query and a fragment')
ok(/port/.test(addressProblem('https://my.server.example:99999')), 'a port out of range')
ok(/spaces/.test(addressProblem('https://my server.example')), 'a space')
{ // every reason the address rules can give has a sentence: nothing falls through to the generic one
  const cases = ['http://a.example', 'a.example', 'https://', 'https://a.example:0', 'https://a.example/../x', 'https://a.example/%41', 'https://a.example?x', 'https://a.example#x', 'https://u@a.example', 'https://a b.example', 'https://' + 'a'.repeat(300) + '.example', 'https://-a.example']
  ok(cases.every((c) => !normalizeServerUrl(c).ok && addressProblem(c) && addressProblem(c) !== 'This address cannot be used.'), 'each kind of bad address gets its own sentence') }

console.log('2. the token')
ok(tokenProblem('') === null && tokenProblem('  ') === null && tokenProblem(undefined) === null, 'empty: nothing to say yet')
ok(tokenProblem('pdt_0123456789abcdef') === null && tokenProblem(' tok\n') === null, 'a good token (pasted with blanks around it) is fine')
ok(/256 characters/.test(tokenProblem('to ken')) && /256 characters/.test(tokenProblem('a'.repeat(257))), 'a space inside, or 257 characters: refused')

console.log('3. when the form says "done"')
ok(isReady('https://my.server.example', 'tok') === true, 'both fields good')
ok(isReady('https://my.server.example', '') === false && isReady('', 'tok') === false && isReady('http://x.example', 'tok') === false && isReady('https://my.server.example', 'to ken') === false, 'anything missing or bad: not ready')

console.log('3b. entering a server, a setup link, and signing in')
{ const { parseSetupLink, enterServer, signIn } = await import(fileUrl(generate('setting/connect.js', { '../../zepp-link/device/serverUrl': SERVER_URL })))
  const code = 'c'.repeat(43), texts = { label: 'l', connected: 'yes', notConnected: 'no', failed: 'failed' }
  const memory = (values) => ({ values, getItem: (k) => values[k], setItem: (k, v) => { values[k] = v } })
  const link = parseSetupLink(' https://My.server.example/#pigeondrop=' + code + '\n')
  ok(link && link.url === 'https://my.server.example' && link.code === code, 'a link gives the address and the code')
  ok([undefined, '', 'https://my.server.example', 'http://my.server.example/#pigeondrop=' + code, 'https://my.server.example/#pigeondrop=x', 'https://my.server.example/#other=' + code].every((t) => parseSetupLink(t) === null), 'anything else is not a link (http neither)')
  let s = memory({ serverUrl: 'https://old.example', serverToken: 'old' })
  enterServer(s, ' https://new.example ')
  ok(s.values.serverUrl === 'https://new.example' && s.values.serverToken === '' && s.values.setupCode === '', 'a new address drops the token of the old one')
  enterServer(s, 'https://my.server.example/#pigeondrop=' + code)
  ok(s.values.serverUrl === 'https://my.server.example' && s.values.setupCode === code, 'a pasted link fills in the address and the code')
  ok(signIn(s, 'http://x.example', texts) === null && signIn(s, '', texts) === null, 'no Connect without a usable address')
  const auth = signIn(s, 'https://my.server.example/', texts)
  ok(auth.authorizeUrl === 'https://my.server.example/connect' && auth.requestTokenUrl === 'https://my.server.example/connect/token' && auth.pkce === true && auth.status === 'no', 'Connect opens that server, with PKCE')
  auth.onAccessToken({ error: 'invalid_grant' }); auth.onAccessToken(undefined)
  ok(s.values.serverToken === '' && signIn(s, 'https://my.server.example', texts).status === 'failed', 'an error answer is not taken for a token')
  auth.onAccessToken({ access_token: ' tok ' })
  ok(s.values.serverToken === 'tok' && s.values.setupCode === '' && signIn(s, 'https://my.server.example', texts).status === 'yes', 'the token is kept and the form says so')
  enterServer(s, 'https://new.example'); auth.onAccessToken({ access_token: 'late' })
  ok(s.values.serverToken === '', 'a token that arrives after the address was changed is dropped')
  enterServer(s, 'https://third.example')
  ok(signIn(s, 'https://third.example', texts).status === 'no', 'a new address does not show the failure of the old one') }

console.log('4. the texts of the form in English and Russian')
{ const source = fs.readFileSync(new URL('../setting/index.js', import.meta.url), 'utf8') + fs.readFileSync(new URL('../setting/problems.js', import.meta.url), 'utf8')
  const keys = Object.keys(en)
  ok(keys.length > 0 && keys.slice().sort().join() === Object.keys(ru).sort().join(), 'the same keys in both tables (' + keys.length + ')')
  ok(keys.every((k) => en[k] !== '' && /[А-Яа-яЁё]/.test(ru[k]) && !/[А-Яа-яЁё]/.test(en[k])), 'every text is there, in its own language')
  ok(keys.every((k) => source.includes("'" + k + "'")), 'no text is left unused')
  const used = [...source.matchAll(/gettext\('(\w+)'\)|\? '(\w+)' : '(\w+)'|: '(address_\w+|token_\w+)'/g)].flatMap((m) => m.slice(1).filter(Boolean))
  ok(used.length > 10 && used.every((k) => k in en), 'every text the form asks for exists') }

process.exit(failures ? 1 : 0)
