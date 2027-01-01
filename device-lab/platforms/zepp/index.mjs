// The Zepp OS (Amazfit) platform: emulated watches with Zepp's own system images. This file is what the lab's core
// and the scenarios see of it; the interface is described in docs/device-lab.md ("Adding a platform").

import fs from 'node:fs'
import { sleep } from '../../core/time.mjs'
import { Emulator } from './qemu.mjs'
import { connectPhone } from './phone.mjs'
import { reportReader } from './reports.mjs'
import { build } from './build.mjs'
import { emulatorBinary, imageFolder, missing, setup } from './setup.mjs'
import catalog from './models.json' with { type: 'json' }

const GRID = catalog.designWidth
const SLOW_CHANGE = 3 // seconds; it normally takes 0.6 to 1
const LANGUAGES = { en: 2, ru: 4 } // the numbers of @zos/settings getLanguage()
// The keyboard keys the simulator gives to the watch's physical keys (Zepp OS documentation, "Guide to using the simulator").
const KEYS = { home: 'home', shortcut: 'end', select: 'ret', back: 'delete', up: 'up', down: 'down' }

export const platform = {
  name: 'zepp',
  title: 'Zepp OS (Amazfit)',
  models: catalog.models,
  withoutImage: catalog.withoutImage,
  // What an emulated watch cannot show, whatever the scenario. Goes into every report.
  notCovered: [
    'microphone and speaker: the emulator has none, recordings are made by the lab',
    'real Bluetooth: range, speed, lost packets, a busy Zepp app',
    'the screen going dark and the system closing the app after it',
    'battery, memory pressure and speed of the real processor',
    'vibration',
    'the Settings App inside the Zepp app',
  ],
  missing,
  setup,
  // lab: what scenarios normally use. no-microphone: the real recorder, which cannot work in the emulator.
  // production: the package as it is released, without anything of the lab in it.
  build: (app, out, log) => build(app, { lab: ['ui', 'media'], 'no-microphone': ['ui'], production: [] }, out, log),
  createWatch: (options) => new ZeppWatch(options),
}

class ZeppWatch {
  constructor({ model, packages, appId, logFile }) {
    Object.assign(this, { model, packages, appId, logFile, grid: GRID, scale: model.screen / GRID })
    this.hexId = appId.toString(16).toUpperCase().padStart(8, '0')
    this.installed = null
  }

  async start() {
    this.emulator = new Emulator({ binary: emulatorBinary(), image: imageFolder(this.model), log: this.logFile })
    await this.emulator.start()
    await this.until(async () => {
      const response = await fetch(`http://127.0.0.1:${this.emulator.port}`, { signal: AbortSignal.timeout(900) }).catch(() => null)
      return response?.status === 200
    }, 60000, 'the watch did not boot')
    this.control = new WebSocket(`ws://127.0.0.1:${this.emulator.port}/SIMULATOR`)
    await new Promise((resolve, reject) => {
      this.control.onopen = resolve
      this.control.onerror = () => reject(new Error('the watch refused the control connection'))
    })
    this.control.onerror = () => {}
  }

  async stop() {
    this.disconnectPhone()
    this.control?.close()
    await this.emulator?.stop()
  }

  // A watch on which the app was never installed, then the app installed and opened. Removing an app removes its files.
  async reset({ variant = 'lab', language = 'en' }) {
    this.disconnectPhone()
    if (this.installed) {
      await this.closeApp()
      this.mark = this.size()
      this.control.send(JSON.stringify({ method: 'Project', type: 'remove', appid: this.hexId }))
      await this.untilLog(/uninstall app\(\d+\) uninstall result\(0\)/, 'the app was not removed')
    }
    this.installed = this.packages[variant].find((p) => p.devices.some((d) => this.model.deviceSources.includes(d)))
    if (!this.installed) throw new Error(`the app has no package for ${this.model.name}`)
    this.control.send(`{"method":"Config","vconfig":"{vcfg_language|int32|${LANGUAGES[language]}\r\n}"}`)
    await sleep(600)

    this.mark = this.size()
    const zip = fs.readFileSync(this.installed.deviceZip)
    const head = `{"method":"Project","type":"install","appid":"${this.hexId}","length":${zip.length},"file":"`
    this.control.send(Buffer.concat([Buffer.from(head), zip, Buffer.from('"}')]))
    await this.untilLog(/install app\(.*\) to js_app success/, 'the app was not installed')
    await sleep(600)
  }

  async openApp() {
    const from = this.size()
    this.control.send(JSON.stringify({ method: 'OpenProject', appid: this.hexId }))
    await this.until(() => /js_rt_loadContiner: succeed/.test(this.read(from)), 15000, 'the app did not open')
    await this.settled()
  }

  // While one page slides over another, a touch goes to the wrong one and can hold the change up for seconds. The
  // system writes onReady when the newest page is in place.
  //
  // A change that takes 5 seconds (a time-out of the system) means that the emulated watch could not keep up with its own
  // clock. The app's timers hardly run then, so nothing seen on such a watch says anything about the app: it is an
  // error of the lab, and the runner repeats the scenario on a new watch. See the clock in qemu.mjs, which prevents it.
  async settled() {
    const change = () => {
      const log = this.read(this.mark)
      const opened = log.lastIndexOf('[js_rt_loadContiner2] path')
      const ready = log.indexOf('run Continer func: onReady', opened)
      return opened < 0 ? 0 : ready < 0 ? null : seconds(log, ready) - seconds(log, opened)
    }
    await this.until(() => change() !== null, 10000, 'the page did not get ready')
    const took = change()
    if (took > SLOW_CHANGE) throw new Error(`the emulated watch is stuck: changing the page took ${took.toFixed(1)} s`)
    await sleep(200)
  }

  // Back to the watch face, which ends the app.
  async closeApp() {
    await this.emulator.press(KEYS.home)
    await sleep(1200)
  }

  async connectPhone(options) {
    this.phone = await connectPhone({ port: this.emulator.port, sideService: this.installed.sideService, ...options })
  }

  disconnectPhone() {
    this.phone?.disconnect()
    this.phone = null
  }

  hasKey(name) {
    return this.model.keys.includes(name)
  }

  async pressKey(name) {
    if (!this.hasKey(name)) throw new Error(`${this.model.name} has no ${name} key`)
    await this.settled()
    return this.emulator.press(KEYS[name])
  }

  // Coordinates are in the design grid, whatever the size of the screen.
  async tap(x, y) {
    await this.settled()
    return this.emulator.tap(x * this.scale, y * this.scale)
  }

  // Back to the page before: every round Zepp OS watch does it on a swipe to the right.
  async back() {
    await this.settled()
    return this.emulator.swipe(30 * this.scale, 240 * this.scale, 430 * this.scale, 240 * this.scale)
  }

  async screenshot() {
    await this.settled()
    return this.emulator.screenshot()
  }

  // What the app has put on the screen: { page, widgets: [{ kind, text, x, y, w, h }] } in the design grid.
  // Only for the variants whose '@zos/ui' is the lab's (shims/ui.js).
  screen() {
    let page = null
    let widgets = new Map()
    let file = null
    const read = reportReader()
    for (const line of this.lines()) {
      const opened = /\[js_rt_loadContiner2\] path: \S+\/(page\/\w+)\.bin/.exec(line)
      if (opened) file = opened[1]
      const event = read(line)
      if (!event) continue
      if (event.type === 'page') {
        page = { id: event.page, name: file }
        widgets = new Map()
      } else if (page && event.page === page.id) {
        if (event.type === 'widget') widgets.set(event.id, event)
        if (event.type === 'change') Object.assign(widgets.get(event.id) ?? {}, event, { type: 'widget' })
        if (event.type === 'delete') widgets.delete(event.id)
      }
    }
    const shown = [...widgets.values()].filter((w) => w.visible !== false && w.visible !== 0)
    return {
      page: page?.name ?? null,
      widgets: shown.map(({ kind, text = '', content, x, y, w, h }) => ({
        ...{ kind, text, content },
        ...{ x: x / this.scale, y: y / this.scale, w: w / this.scale, h: h / this.scale },
      })),
    }
  }

  // What the lab's parts inside the app reported since the last reset, for example type 'recorded'.
  reports(type) {
    return this.lines().map(reportReader()).filter((event) => event?.type === type)
  }

  // What went wrong with the emulator itself since the last reset, or null. Its network code, which stands in for
  // Bluetooth, fails now and then when messages follow each other closely. A real watch has a real radio there, so a
  // scenario that failed after that has to be repeated. Only these signs count: an app that hangs is the app's fault.
  fault() {
    const log = this.read(this.mark ?? 0)
    if (log.includes('LwipASSERT')) return 'the network code of the emulated watch failed'
    if (this.phone?.broken()) return `the emulated watch broke the link to the phone (${this.phone.broken()})`
    // Every js_ble_send is followed by this line, whether or not there is a link.
    if (log.lastIndexOf('js_ble_send size') > log.lastIndexOf('Send_Data_JS_to_app')) return 'the emulated watch hung while sending'
    return null
  }

  // Uncaught errors of the app's own code.
  errors() {
    return this.lines().filter((line) => /quickjs/.test(line) && /\b(TypeError|ReferenceError|SyntaxError|RangeError|InternalError|uncaught)\b/i.test(line))
  }

  // The watch's log since the last reset, without colours.
  lines() {
    return this.read(this.mark ?? 0).replace(/\x1b?\[\d+m/g, '').split(/\r?\n/)
  }

  size() {
    return fs.existsSync(this.logFile) ? fs.statSync(this.logFile).size : 0
  }

  read(from) {
    return fs.existsSync(this.logFile) ? fs.readFileSync(this.logFile).subarray(from).toString('latin1') : ''
  }

  untilLog(pattern, message, ms = 15000) {
    return this.until(() => pattern.test(this.read(this.mark)), ms, message)
  }

  async until(condition, ms, message) {
    for (const end = Date.now() + ms; ; await sleep(200)) {
      if (await condition()) return
      if (this.emulator.exitCode !== null) throw new Error(`the emulator stopped (${this.emulator.exitCode})`)
      if (Date.now() > end) throw new Error(message)
    }
  }
}

// The time in the log line around `at`, in seconds of the day.
function seconds(log, at) {
  const [, h, m, s] = /\](\d+):(\d+):(\d+\.\d+)/.exec(log.slice(log.lastIndexOf('\n', at) + 1, at + 1)) ?? []
  return h * 3600 + m * 60 + Number(s)
}
