// One scenario on one watch: what a scenario can do and what it found. A scenario speaks of texts, buttons and keys;
// how they are pressed is the platform's business, so the same scenario runs on every platform.

import { lightReach } from './image.mjs'
import { sleep } from './time.mjs'

// A failed check that leaves nothing to go on with.
export class Stop extends Error {}

export class Session {
  constructor({ watch, app, language, server, save }) {
    Object.assign(this, { watch, app, language, server, save })
    this.steps = []
    this.checks = []
    this.screenshots = []
  }

  // The app's text for `key` in the language of the watch.
  text(key, values) {
    return this.app.text(this.language, key, values)
  }

  step(title) {
    this.steps.push(title)
  }

  // A named expectation. The name is part of the finding's identity between runs: do not put values into it.
  check(id, ok, { expected, actual } = {}) {
    this.checks.push({ id, status: ok ? 'pass' : 'fail', step: this.steps.length, expected: plain(expected), actual: plain(actual) })
    return ok
  }

  must(id, ok, details) {
    if (!this.check(id, ok, details)) throw new Stop(id)
  }

  async waitFor(condition, ms = 8000) {
    for (const end = Date.now() + ms; Date.now() < end; await sleep(200)) {
      const value = await condition()
      if (value) return value
    }
    return condition()
  }

  texts() {
    return this.watch.screen().widgets.map((w) => w.text).filter(Boolean)
  }

  shows(text) {
    return this.texts().some((shown) => shown.includes(text))
  }

  async expectText(key, values, ms) {
    const text = this.text(key, values)
    return this.check(`shows ${key}`, await this.waitFor(() => this.shows(text), ms), { expected: text, actual: this.texts() })
  }

  // Presses the button with the app's text `key`. Waits for the button: the page may still be opening.
  async press(key, values) {
    const text = this.text(key, values)
    this.step(`press "${oneLine(text)}"`)
    const button = await this.waitFor(() => this.watch.screen().widgets.find((w) => w.kind === 'BUTTON' && w.text === text))
    this.must(`has button ${key}`, !!button, { expected: text, actual: this.texts() })
    await this.watch.tap(button.x + button.w / 2, button.y + button.h / 2)
    await sleep(200)
  }

  async key(name) {
    this.step(`press the ${name} key`)
    await this.watch.pressKey(name)
  }

  async back() {
    this.step('swipe back')
    const before = this.watch.screen().page
    await this.watch.back()
    this.must('swipe goes back', await this.waitFor(() => this.watch.screen().page !== before), { expected: `a page other than ${before}`, actual: before })
  }

  // A screenshot once the picture stands still, and the checks every screen has to pass.
  async shot(name) {
    let image = await this.watch.screenshot()
    for (let i = 0; i < 8; i++) {
      await sleep(250)
      const next = await this.watch.screenshot()
      const still = next.pixels.equals(image.pixels)
      image = next
      if (still) break
    }
    this.screenshots.push({ name, file: this.save(name, image), step: this.steps.length })
    const limit = this.app.safeRadius
    const reach = lightReach(image, this.watch.grid)
    this.check(`${name}: texts stay off the round edge`, reach.radius <= limit, {
      expected: `at most ${limit} px from the centre (of ${this.watch.grid / 2})`,
      actual: `${reach.radius.toFixed(1)} px at ${reach.at}`,
    })
    return image
  }
}

const oneLine = (text) => text.replace(/\s*\n\s*/g, ' ')
const plain = (value) => (value === undefined ? undefined : typeof value === 'string' ? value : JSON.stringify(value))
