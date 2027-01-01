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

console.log('4. the texts of the form in English and Russian')
{ const source = fs.readFileSync(new URL('../setting/index.js', import.meta.url), 'utf8') + fs.readFileSync(new URL('../setting/problems.js', import.meta.url), 'utf8')
  const keys = Object.keys(en)
  ok(keys.length > 0 && keys.slice().sort().join() === Object.keys(ru).sort().join(), 'the same keys in both tables (' + keys.length + ')')
  ok(keys.every((k) => en[k] !== '' && /[А-Яа-яЁё]/.test(ru[k]) && !/[А-Яа-яЁё]/.test(en[k])), 'every text is there, in its own language')
  ok(keys.every((k) => source.includes("'" + k + "'")), 'no text is left unused')
  const used = [...source.matchAll(/gettext\('(\w+)'\)|\? '(\w+)' : '(\w+)'|: '(address_\w+|token_\w+)'/g)].flatMap((m) => m.slice(1).filter(Boolean))
  ok(used.length > 10 && used.every((k) => k in en), 'every text the form asks for exists') }

process.exit(failures ? 1 : 0)
