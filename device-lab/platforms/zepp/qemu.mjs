// One emulated watch: the QEMU that comes with the Zepp OS Simulator, started without a window and driven over QMP
// (QEMU's own control protocol): key presses, touches, screenshots. Nothing here knows about Zepp OS or the app.

import { spawn } from 'node:child_process'
import fs from 'node:fs'
import net from 'node:net'
import path from 'node:path'
import { decodePpm } from '../../core/image.mjs'
import { sleep } from '../../core/time.mjs'

// The watch's web server, which installs apps and carries the "Bluetooth" link, always listens on this port inside.
const GUEST_PORT = 7833

// A port nobody uses now. (Another program could take it before the emulator does; the start then fails and is retried.)
export function freePort() {
  return new Promise((resolve, reject) => {
    const server = net.createServer()
    server.on('error', reject)
    server.listen(0, '127.0.0.1', () => {
      const { port } = server.address()
      server.close(() => resolve(port))
    })
  })
}

export class Emulator {
  // binary: qemu-system-arm; image: the folder with main.elf and norflash.bin; log: the file for the watch's log.
  constructor({ binary, image, log }) {
    Object.assign(this, { binary, image, log, output: '', replies: [], exitCode: null })
  }

  async start() {
    this.port = await freePort()
    const control = await freePort()
    fs.rmSync(this.log, { force: true })
    this.process = spawn(
      this.binary,
      [
        ...['-M', 'mps2-an521', '-semihosting', '-display', 'none'],
        // -snapshot: what the watch writes goes to a temporary file, the downloaded image never changes.
        ...['-snapshot', '-drive', `file=${path.join(this.image, 'norflash.bin')},bus=0,unit=0,format=raw`],
        // The watch's clock counts its instructions (8 ns each) instead of following the computer's. Without this a busy
        // computer makes the watch too slow for its own deadlines: pages take 5 seconds to change and the app's timers
        // hardly run. With it the watch only gets slower as a whole, and keeps to real time when the computer can.
        ...['-icount', 'shift=3,align=on'],
        ...['-kernel', path.join(this.image, 'main.elf')],
        // restrict: the watch's system has no way out to the network, only the lab's way in.
        ...['-nic', `user,id=usernet,restrict=on,hostfwd=tcp:127.0.0.1:${this.port}-:${GUEST_PORT},model=lan9118`],
        ...['-serial', `file:${this.log}`, '-qmp', `tcp:127.0.0.1:${control},server=on,wait=off`],
      ],
      { cwd: path.dirname(this.binary), stdio: ['ignore', 'pipe', 'pipe'] },
    )
    const collect = (data) => {
      this.output = (this.output + data).slice(-20000)
    }
    this.process.stdout.on('data', collect)
    this.process.stderr.on('data', collect)
    this.process.on('error', (error) => {
      this.output += error
      this.exitCode = -1
    })
    this.process.on('exit', (code, signal) => {
      this.exitCode = code ?? signal
      for (const { reject } of this.replies.splice(0)) reject(new Error(`the emulator stopped (${this.exitCode})`))
    })
    // A crash of the lab must not leave emulators running.
    this.killOnExit = () => this.process.kill()
    process.on('exit', this.killOnExit)

    for (let i = 0; !this.socket; i++) {
      if (i === 40 || this.exitCode !== null) throw new Error('the emulator did not start: ' + this.output.slice(-500))
      await sleep(250)
      await this.connect(control).catch(() => {})
    }
    await this.command('qmp_capabilities')
  }

  connect(port) {
    return new Promise((resolve, reject) => {
      const socket = net.connect(port, '127.0.0.1')
      let buffer = ''
      socket.on('error', reject)
      socket.on('data', (data) => {
        buffer += data
        for (let end = buffer.indexOf('\n'); end >= 0; end = buffer.indexOf('\n')) {
          const line = buffer.slice(0, end).trim()
          buffer = buffer.slice(end + 1)
          if (!line) continue
          const message = JSON.parse(line)
          if (message.QMP) {
            this.socket = socket
            resolve()
          } else if (message.error) {
            this.replies.shift()?.reject(new Error(message.error.desc))
          } else if ('return' in message) {
            this.replies.shift()?.resolve(message.return)
          } // anything else is an event, which nobody waits for
        }
      })
    })
  }

  command(execute, args) {
    if (this.exitCode !== null) return Promise.reject(new Error(`the emulator stopped (${this.exitCode})`))
    return new Promise((resolve, reject) => {
      this.replies.push({ resolve, reject })
      this.socket.write(JSON.stringify({ execute, arguments: args }) + '\n')
    })
  }

  async screenshot() {
    const file = this.log + '.ppm'
    await this.command('screendump', { filename: file })
    const image = decodePpm(fs.readFileSync(file))
    fs.rmSync(file, { force: true })
    return image
  }

  input(...events) {
    return this.command('input-send-event', { events })
  }

  // The touch screen is a mouse that only knows relative moves: go to the top left corner first, then out from there.
  async moveTo(x, y) {
    for (let i = 0; i < 6; i++) {
      await this.moveBy(-100, -100)
      await sleep(15)
    }
    await sleep(100) // moves the watch has not read yet would be added up with the next ones
    for (let at = { x: 0, y: 0 }; at.x < x || at.y < y; ) {
      const dx = Math.min(100, x - at.x)
      const dy = Math.min(100, y - at.y)
      await this.moveBy(dx, dy)
      at = { x: at.x + dx, y: at.y + dy }
      await sleep(15)
    }
  }

  moveBy(dx, dy) {
    return this.input({ type: 'rel', data: { axis: 'x', value: dx } }, { type: 'rel', data: { axis: 'y', value: dy } })
  }

  touch(down) {
    return this.input({ type: 'btn', data: { button: 'left', down } })
  }

  async tap(x, y) {
    await this.moveTo(Math.round(x), Math.round(y))
    await sleep(40)
    await this.touch(true)
    await sleep(120)
    await this.touch(false)
  }

  async swipe(x1, y1, x2, y2, steps = 12) {
    await this.moveTo(Math.round(x1), Math.round(y1))
    await sleep(40)
    await this.touch(true)
    let done = { x: 0, y: 0 }
    for (let i = 1; i <= steps; i++) {
      const next = { x: Math.round(((x2 - x1) * i) / steps), y: Math.round(((y2 - y1) * i) / steps) }
      await this.moveBy(next.x - done.x, next.y - done.y)
      done = next
      await sleep(16)
    }
    await this.touch(false)
  }

  async press(qcode, ms = 120) {
    const key = (down) => this.input({ type: 'key', data: { down, key: { type: 'qcode', data: qcode } } })
    await key(true)
    await sleep(ms)
    await key(false)
  }

  async stop() {
    if (!this.process) return
    if (this.exitCode === null && this.socket) await Promise.race([this.command('quit').catch(() => {}), sleep(1500)])
    for (let i = 0; i < 10 && this.exitCode === null; i++) await sleep(100)
    if (this.exitCode === null) this.process.kill()
    this.socket?.destroy()
    process.off('exit', this.killOnExit)
  }
}
