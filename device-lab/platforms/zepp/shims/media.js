// Lab builds only: stands in for '@zos/media'. The emulator has neither a microphone nor a speaker: a real recorder
// refuses to start there ("_media_start not available to start!") without telling the app. This recorder writes a
// known recording in the format of the watch ([4 bytes length, big-endian][4 unknown bytes][Opus packet], 50 packets a
// second, see CLAUDE.md), so the lab can compare what reaches the server byte by byte. The player only reports.

import { id, codec } from '@zos/media'
import { openSync, writeSync, closeSync, statSync, O_WRONLY, O_CREAT, O_TRUNC } from '@zos/fs'
import { report } from './log'

export { id, codec }

const PACKETS_PER_SECOND = 50
const PACKET = 45 // bytes of a packet: a minute is then about 156 KB, like a real one
const HEADER = 8

// After three seconds the time runs 20 times faster, so a recording of a minute takes six seconds to make.
function seconds(ms) {
  const s = ms / 1000
  return s <= 3 ? s : 3 + (s - 3) * 20
}

const path = (url) => url.replace('data://', '')

function recorder() {
  let file
  let started
  return {
    setFormat(format, options) {
      file = path(options.target_file)
    },
    start() {
      started = Date.now()
    },
    stop() {
      const count = Math.max(1, Math.min(3000, Math.round(seconds(Date.now() - started) * PACKETS_PER_SECOND)))
      const bytes = new Uint8Array(count * (HEADER + PACKET))
      for (let i = 0; i < count; i++) {
        const at = i * (HEADER + PACKET)
        bytes[at + 3] = PACKET
        bytes[at + HEADER] = 0x48 // SILK wideband, 20 ms, mono: what the real recorder writes
        for (let j = 1; j < PACKET; j++) bytes[at + HEADER + j] = (i * 7 + j) & 255
      }
      const fd = openSync({ path: file, flag: O_WRONLY | O_CREAT | O_TRUNC })
      const written = writeSync({ fd, buffer: bytes.buffer })
      closeSync({ fd })
      report('recorded', { packets: count, packetBytes: PACKET, written })
    },
  }
}

function player() {
  const listeners = {}
  let file
  const emit = (event, value) => setTimeout(() => (listeners[event] || []).forEach((callback) => callback(value)), 50)
  return {
    event: { PREPARE: 'prepare', COMPLETE: 'complete' },
    source: { FILE: 'file' },
    addEventListener(event, callback) {
      ;(listeners[event] = listeners[event] || []).push(callback)
    },
    setSource(source, options) {
      file = path(options.file)
    },
    prepare() {
      const stat = statSync({ path: file })
      emit('prepare', !!stat && stat.size > 0)
    },
    start() {
      report('playing', { file })
      setTimeout(() => emit('complete'), 800)
    },
    stop() {},
  }
}

export function create(type) {
  return type === id.PLAYER ? player() : recorder()
}
