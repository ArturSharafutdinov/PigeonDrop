#!/usr/bin/env node
// Makes the store's screenshots (docs/publishing.md) from a complete device-lab run: 360 x 360 px PNG, transparent outside
// the round screen, in every language of the listing.
//
//     node scripts/store-screenshots.mjs device-lab/out/<run>     # writes docs/store/screenshots/<language>-<n>-<name>.png

import fs from 'node:fs'
import path from 'node:path'
import zlib from 'node:zlib'
import { fileURLToPath } from 'node:url'

const SIZE = 360
const MODEL = 'active-2'
const LANGUAGES = ['en', 'ru']
const SCREENS = [
  ['1-record', 'screens-main'],
  ['2-recording', 'record-and-deliver-recording'],
  ['3-sent', 'record-and-deliver-sent'],
  ['4-recordings', 'record-and-deliver-list'],
]

// Only the kind of PNG the lab writes: 24-bit RGB, every row unfiltered (device-lab/core/image.mjs).
function decode(png) {
  const width = png.readUInt32BE(16)
  const height = png.readUInt32BE(20)
  if (png[24] !== 8 || png[25] !== 2 || png[28] !== 0) throw new Error('not a screenshot of the lab')
  const data = []
  for (let at = 8; at < png.length; at += 12 + png.readUInt32BE(at)) {
    if (png.toString('latin1', at + 4, at + 8) === 'IDAT') data.push(png.subarray(at + 8, at + 8 + png.readUInt32BE(at)))
  }
  const raw = zlib.inflateSync(Buffer.concat(data))
  const row = width * 3 + 1
  for (let y = 0; y < height; y++) if (raw[y * row] !== 0) throw new Error('not a screenshot of the lab')
  return { width, height, at: (x, y, c) => raw[y * row + 1 + x * 3 + c] }
}

// Every pixel is the average of the area it covers, and the edge of the circle is smooth. The outermost 2 px of the screen
// are left out: there the emulator's grey shines through.
function toStore(image) {
  if (image.width !== image.height) throw new Error(`a screen of ${image.width} x ${image.height} is not round`)
  const out = Buffer.alloc(SIZE * SIZE * 4)
  const inset = 2
  const scale = (image.width - 2 * inset) / SIZE
  const middle = (SIZE - 1) / 2
  for (let y = 0; y < SIZE; y++) {
    for (let x = 0; x < SIZE; x++) {
      const alpha = Math.min(1, Math.max(0, SIZE / 2 - Math.hypot(x - middle, y - middle)))
      if (alpha === 0) continue
      const [x0, x1, y0, y1] = [x, x + 1, y, y + 1].map((v) => inset + v * scale)
      const sum = [0, 0, 0]
      for (let sy = Math.floor(y0); sy < y1; sy++) {
        for (let sx = Math.floor(x0); sx < x1; sx++) {
          const weight = (Math.min(sx + 1, x1) - Math.max(sx, x0)) * (Math.min(sy + 1, y1) - Math.max(sy, y0))
          for (let c = 0; c < 3; c++) sum[c] += weight * image.at(sx, sy, c)
        }
      }
      for (let c = 0; c < 3; c++) out[(y * SIZE + x) * 4 + c] = Math.round(sum[c] / (scale * scale))
      out[(y * SIZE + x) * 4 + 3] = Math.round(alpha * 255)
    }
  }
  return out
}

function encode(pixels) {
  const chunk = (type, data) => {
    const out = Buffer.alloc(12 + data.length)
    out.writeUInt32BE(data.length, 0)
    out.write(type, 4, 'latin1')
    data.copy(out, 8)
    out.writeUInt32BE(zlib.crc32(out.subarray(4, 8 + data.length)) >>> 0, 8 + data.length)
    return out
  }
  const header = Buffer.alloc(13)
  header.writeUInt32BE(SIZE, 0)
  header.writeUInt32BE(SIZE, 4)
  header[8] = 8
  header[9] = 6 // RGBA
  const raw = Buffer.alloc((SIZE * 4 + 1) * SIZE)
  for (let y = 0; y < SIZE; y++) pixels.copy(raw, y * (SIZE * 4 + 1) + 1, y * SIZE * 4, (y + 1) * SIZE * 4)
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', header), chunk('IDAT', zlib.deflateSync(raw, { level: 9 })), chunk('IEND', Buffer.alloc(0))])
}

const run = process.argv[2]
if (!run) {
  console.error('usage: node scripts/store-screenshots.mjs device-lab/out/<run>')
  process.exit(2)
}
const report = JSON.parse(fs.readFileSync(path.join(run, 'report.json'), 'utf8'))
if (report.summary.status !== 'pass' || report.app.modified) {
  console.error('the run has to have passed, on a committed version of the app')
  process.exit(1)
}
const target = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', 'docs', 'store', 'screenshots')
fs.mkdirSync(target, { recursive: true })
for (const language of LANGUAGES) {
  for (const [name, shot] of SCREENS) {
    const source = path.join(run, 'shots', `${MODEL}-${language}-${shot}.png`)
    fs.writeFileSync(path.join(target, `${language}-${name}.png`), encode(toStore(decode(fs.readFileSync(source)))))
  }
}
console.log(`${LANGUAGES.length * SCREENS.length} screenshots of ${report.app.commit} in docs/store/screenshots`)
