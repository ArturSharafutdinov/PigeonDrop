// What a person does with PigeonDrop, and what must come of it. `s` is the session (core/session.mjs): the scenarios
// name texts by their keys in PigeonDrop/i18n, so one scenario serves every language, screen and platform.
//
//   languages: 'all'  - run in every language (screens with many texts); otherwise English only
//   needsKey          - only on models that have this key
//   variant           - which build of the app to use (platforms/*/index.mjs, `build`)
//   open: false       - the scenario opens the app itself

import { readOgg } from '../../../PigeonDrop/test/helpers/ogg.mjs'
import { difference } from '../../core/image.mjs'
import { sleep } from '../../core/time.mjs'

// From the main page through the pairing and back to the main page.
async function pair(s, { shots = false } = {}) {
  const shot = (name) => (shots ? s.shot(name) : undefined)
  await s.press('main.settings')
  await s.expectText('settings.not_paired')
  await shot('settings')
  await s.press('settings.connection')
  await s.expectText('connection.default_unpaired')
  await shot('connection')
  await s.press('connection.qr')
  await s.expectText('pair.scan', { code: s.server.userCode })
  const code = s.watch.screen().widgets.find((w) => w.kind === 'QRCODE')
  s.check('the QR code leads to the pairing page', !!code?.content?.includes(`/pair?code=${s.server.userCode}`), { actual: code?.content })
  await shot('pairing code')
  s.step('the person approves the pairing')
  s.server.approved = true
  s.must('the watch learns that it is paired', await s.expectText('pair.done', undefined, 15000))
  await shot('paired')
  await s.back()
  await s.expectText('settings.paired')
  await s.back()
}

async function record(s, ms = 1500) {
  await s.press('main.record')
  await s.expectText('main.recording')
  await sleep(ms)
  await s.press('main.stop')
}

const delivered = (s, count, ms = 15000) => s.waitFor(() => s.server.messages.size >= count, ms)

// Every byte the lab's recorder wrote (platforms/zepp/shims/media.js) is in the file the server got.
function checkAudio(s, number = 0) {
  const audio = [...s.server.messages.values()][number]
  const made = s.watch.reports('recorded')[number]
  if (!s.check('the recording reached the server', !!audio && !!made)) return
  const ogg = readOgg(audio)
  s.check('the audio is a valid Ogg/Opus file', ogg.problems.length === 0, { actual: ogg.problems })
  const intact = ogg.audio.every((p, i) => p.length === made.packetBytes && p[0] === 0x48 && p.subarray(1).every((v, j) => v === ((i * 7 + j + 1) & 255)))
  s.check('no packet is lost or changed', intact && ogg.audio.length === made.packets, { expected: `${made.packets} packets`, actual: `${ogg.audio.length} packets${intact ? '' : ', some changed'}` })
}

export const scenarios = [
  {
    id: 'setup-link',
    title: 'A setup link for a Personal Server',
    languages: 'all',
    async run(s) {
      Object.assign(s.server.settings, { serverUrl: 'https://drop.example.org', setupCode: 'code-1' })
      await s.press('main.settings')
      await s.press('settings.connection')
      await s.expectText('connection.default_unpaired')
      await s.press('connection.personal')
      await s.expectText('connection.link_expired')
      await s.shot('link expired')
      s.server.offline = true
      await s.press('connection.personal')
      await s.expectText('connection.no_server')
      await s.shot('no server')
      s.server.offline = false
      await s.press('connection.personal')
      await s.expectText('connection.link_expired')
      s.server.exchange = 'proxy'
      await s.press('connection.personal')
      await s.expectText('connection.no_server')
      s.server.exchange = 'expired'
      await s.press('connection.personal')
      await s.expectText('connection.link_expired')
      s.server.exchange = 'hang'
      await s.press('connection.personal')
      await s.expectText('connection.reading')
      await s.expectText('connection.no_server', undefined, 14500)
      s.server.exchange = 'ok'
      await s.press('connection.personal')
      s.check('the confirmation opens', await s.waitFor(() => s.watch.screen().page.includes('server')), { actual: s.watch.screen().page })
      s.check('the confirmation shows the host', await s.waitFor(() => s.texts().some((x) => x.split('\n').some((line) => line.trim() === 'drop.example.org'))), { actual: s.texts() })
      await s.shot('confirmation')
      s.check('the token is stored and the code is gone', s.server.settings.serverToken === 'own_' + 'y'.repeat(40) && s.server.settings.setupCode === '', { actual: s.server.settings })
      s.check('the code is sent to the entered server', s.server.exchanges.every((e) => e.url === 'https://drop.example.org/connect/token' && e.data.code === 'code-1' && e.data.grant_type === 'setup_code'), { actual: s.server.exchanges[0] })
    },
  },
  {
    id: 'screens',
    title: 'Every screen on the way to a paired watch',
    languages: 'all',
    async run(s) {
      await s.expectText('main.idle')
      await s.shot('main')
      await s.press('main.list')
      await s.expectText('list.empty')
      await s.shot('no recordings')
      await s.back()
      await pair(s, { shots: true })
      await s.press('main.settings')
      await s.press('settings.connection')
      await s.expectText('connection.default_paired')
      await s.shot('connection, paired')
      await s.press('connection.personal')
      await s.expectText('connection.not_set')
      await s.shot('no personal server entered')
    },
  },
  {
    id: 'record-and-deliver',
    title: 'A recording goes to the server and can be played',
    languages: 'all',
    async run(s) {
      await pair(s)
      await s.press('main.record')
      await s.expectText('main.recording')
      await s.shot('recording')
      await s.press('main.stop')
      await delivered(s, 1)
      checkAudio(s)
      await s.expectText('main.sent')
      await s.shot('sent')
      await s.press('main.list')
      const item = await s.waitFor(() => s.watch.screen().widgets.find((w) => w.kind === 'BUTTON' && w.text.startsWith('№1')))
      s.must('the recording is in the list', !!item, { actual: s.texts() })
      await s.shot('list')
      s.step('press the recording')
      await s.watch.tap(item.x + item.w / 2, item.y + item.h / 2)
      s.check('the recording is played', await s.waitFor(() => s.watch.reports('playing').length > 0))
    },
  },
  {
    id: 'shortcut-key',
    title: 'The shortcut key starts and stops a recording',
    needsKey: 'shortcut',
    async run(s) {
      await pair(s)
      await sleep(500)
      await s.key('shortcut')
      s.must('the key starts a recording', await s.expectText('main.recording'))
      await sleep(1500)
      await s.key('shortcut')
      await delivered(s, 1)
      checkAudio(s)
      await s.expectText('main.sent')
    },
  },
  {
    id: 'cancel',
    title: 'A cancelled recording goes nowhere',
    async run(s) {
      await pair(s)
      await s.press('main.record')
      await s.expectText('main.recording')
      await sleep(1000)
      await s.press('main.cancel')
      await s.expectText('main.cancelled')
      await s.shot('cancelled')
      await sleep(3000)
      s.check('nothing is sent', s.server.messages.size === 0, { expected: 0, actual: s.server.messages.size })
      await s.press('main.list')
      await s.expectText('list.empty')
    },
  },
  {
    id: 'long-recording',
    title: 'A recording of a full minute arrives whole',
    async run(s) {
      await pair(s)
      await record(s, 6500) // the lab's recorder makes a minute of audio out of it
      const made = await s.waitFor(() => s.watch.reports('recorded')[0])
      s.must('a minute was recorded', made?.packets === 3000, { expected: 3000, actual: made?.packets })
      await delivered(s, 1, 100000) // eleven parts, up to 5 s each on the slower system images
      checkAudio(s)
      await s.expectText('main.sent')
      s.check('it is sent once', s.server.messages.size === 1 && s.server.repeats === 0, { actual: { messages: s.server.messages.size, repeats: s.server.repeats } })
    },
  },
  {
    id: 'no-server',
    title: 'Without a server the recording waits and goes out later',
    languages: 'all',
    async run(s) {
      await pair(s)
      s.step('the phone loses its connection')
      s.server.offline = true
      await record(s)
      await s.expectText('link.server', undefined, 15000)
      await s.expectText('main.queued', { pending: 1 })
      await s.shot('server unreachable')
      s.step('the connection is back')
      s.server.offline = false
      await record(s)
      await delivered(s, 2)
      s.check('both recordings arrive', s.server.messages.size === 2, { expected: 2, actual: s.server.messages.size })
      checkAudio(s, 0)
      await s.expectText('main.sent')
    },
  },
  {
    id: 'no-phone',
    title: 'Without the phone the recording waits and the watch says what to do',
    languages: 'all',
    async run(s) {
      await pair(s)
      s.step('the Zepp app stops answering')
      s.watch.disconnectPhone()
      await record(s)
      await s.expectText('link.phone', undefined, 35000)
      await s.shot('phone unreachable')
      s.step('the Zepp app is back')
      await s.connectPhone()
      await record(s)
      await delivered(s, 2, 25000)
      s.check('both recordings arrive', s.server.messages.size === 2, { expected: 2, actual: s.server.messages.size })
    },
  },
  {
    id: 'record-before-pairing',
    title: 'A recording made before pairing goes out after it',
    languages: 'all',
    async run(s) {
      await record(s)
      await s.expectText('main.saved_unpaired')
      await s.shot('saved, not paired')
      await sleep(2000)
      s.check('nothing is sent without a token', s.server.messages.size === 0, { expected: 0, actual: s.server.messages.size })
      await pair(s)
      await delivered(s, 1)
      checkAudio(s)
    },
  },
  {
    id: 'pairing-revoked',
    title: 'After the pairing is revoked the watch says so and keeps the recording',
    languages: 'all',
    async run(s) {
      await pair(s)
      s.step('the person revokes the watch on the website')
      s.server.revoked = true
      await record(s)
      await s.expectText('main.pairing_revoked', undefined, 15000)
      await s.expectText('main.queued', { pending: 1 })
      await s.shot('pairing revoked')
      await s.press('main.settings')
      await s.expectText('settings.not_paired')
    },
  },
  {
    id: 'restart',
    title: 'The queue survives closing the app',
    async run(s) {
      await pair(s)
      s.server.offline = true
      await record(s)
      await s.expectText('link.server', undefined, 15000)
      s.step('close the app and open it again with the connection back')
      await s.watch.closeApp()
      s.server.offline = false
      await s.watch.openApp()
      await delivered(s, 1, 20000)
      checkAudio(s)
    },
  },
  {
    id: 'check-connection',
    title: 'The connection check names what is wrong',
    languages: 'all',
    async run(s) {
      await s.press('main.settings')
      await s.press('settings.check')
      await s.expectText('settings.check_unpaired')
      await s.shot('check, not paired')
      await s.back()
      s.server.calls.length = 0
      await pair(s)
      await s.press('main.settings')
      await s.press('settings.check')
      await s.expectText('settings.check_ok')
      await s.shot('check, all good')
      s.server.offline = true
      await s.press('settings.check')
      await s.expectText('settings.check_server_down')
      await s.shot('check, no server')
    },
  },
  {
    id: 'clear-memory',
    title: 'Clearing the memory takes two presses and deletes the recordings',
    languages: 'all',
    async run(s) {
      await record(s)
      await s.press('main.settings')
      await s.press('settings.clear')
      await s.expectText('settings.confirm_clear', { count: 1 })
      await s.shot('confirm clearing')
      await s.press('settings.press_again')
      await s.expectText('settings.cleared', { removed: 1 })
      await s.shot('cleared')
      await s.back()
      await s.press('main.list')
      await s.expectText('list.empty')
    },
  },
  {
    id: 'storage-warning',
    title: 'The watch warns when the storage on the server runs out',
    languages: 'all',
    async run(s) {
      await pair(s)
      for (const state of ['nearly_full', 'full']) {
        s.step(`the server answers that the storage is ${state}`)
        s.server.storage = state
        await record(s)
        await s.expectText(`storage.${state}.title`, undefined, 15000)
        await s.shot(`storage ${state}`)
        s.check(`the ${state} warning closes by itself`, await s.waitFor(() => s.watch.screen().page === 'page/index', 15000), { actual: s.watch.screen().page })
      }
    },
  },
  {
    id: 'microphone-fails',
    title: 'A recorder that does not start is not reported as a sent recording',
    languages: 'all',
    variant: 'no-microphone',
    async run(s) {
      await pair(s)
      await record(s)
      await sleep(2500)
      const sent = s.shows(s.text('main.sent'))
      s.check('the watch does not claim to have sent anything', !sent, { expected: 'no "Sent": nothing was recorded', actual: s.texts() })
      await s.expectText('main.nothing_recorded', undefined, 1000)
      await s.shot('nothing recorded')
      s.check('nothing reaches the server', s.server.messages.size === 0, { expected: 0, actual: s.server.messages.size })
    },
  },
  {
    id: 'release-package',
    title: 'The package for the store opens and looks like the one under test',
    variant: 'production',
    async run(s) {
      const release = await s.shot('main, release package')
      await s.restartWith('lab')
      const lab = await s.shot('main, lab package')
      const share = difference(release, lab)
      s.check('both packages show the same', share < 0.002, { expected: 'under 0.2% of the pixels differ', actual: `${(share * 100).toFixed(2)}%` })
    },
  },
]
