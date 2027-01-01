// Screenshots: 24-bit RGB images, written and read as PNG (only the plain kind this file writes), and what the lab
// measures on them. No dependencies.

import zlib from 'node:zlib'

const SIGNATURE = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10])

// `pixels` is width * height * 3 bytes, row by row.
export function encodePng({ width, height, pixels }) {
  const row = width * 3
  const raw = Buffer.alloc((row + 1) * height) // every row starts with filter type 0
  for (let y = 0; y < height; y++) pixels.copy(raw, y * (row + 1) + 1, y * row, (y + 1) * row)
  const header = Buffer.alloc(13)
  header.writeUInt32BE(width, 0)
  header.writeUInt32BE(height, 4)
  header[8] = 8 // bits per channel
  header[9] = 2 // RGB
  return Buffer.concat([SIGNATURE, chunk('IHDR', header), chunk('IDAT', zlib.deflateSync(raw)), chunk('IEND', Buffer.alloc(0))])
}

function chunk(type, data) {
  const out = Buffer.alloc(12 + data.length)
  out.writeUInt32BE(data.length, 0)
  out.write(type, 4, 'latin1')
  data.copy(out, 8)
  out.writeUInt32BE(zlib.crc32(out.subarray(4, 8 + data.length)) >>> 0, 8 + data.length)
  return out
}

// A binary PPM (P6), the format QEMU's `screendump` writes. QEMU pads every row to a multiple of four bytes, which the
// format does not allow for and the header does not say, so the padding is recognised by the length of the data.
export function decodePpm(file) {
  const header = /^P6\s+(\d+)\s+(\d+)\s+255\s/.exec(file.subarray(0, 40).toString('latin1'))
  if (!header) throw new Error('not a P6 image')
  const width = Number(header[1])
  const height = Number(header[2])
  const data = file.subarray(header[0].length)
  const row = width * 3
  const padded = (row + 3) & ~3
  if (data.length === row * height) return { width, height, pixels: Buffer.from(data) }
  if (data.length !== padded * height) throw new Error(`a ${width}x${height} image with ${data.length} bytes of pixels`)
  const pixels = Buffer.alloc(row * height)
  for (let y = 0; y < height; y++) data.copy(pixels, y * row, y * padded, y * padded + row)
  return { width, height, pixels }
}

// How far from the centre of a round screen its light pixels (texts, icons) reach, in units of a `grid` px wide
// design. Mid-grey is not counted: buttons may come closer to the edge than texts, and an emulator may paint what is
// outside of the round screen grey.
export function lightReach({ width, height, pixels }, grid) {
  const cx = (width - 1) / 2
  const cy = (height - 1) / 2
  let max = 0
  let at = null
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const i = (y * width + x) * 3
      if (pixels[i] < 200 || pixels[i + 1] < 200 || pixels[i + 2] < 200) continue
      const r = Math.hypot(x - cx, y - cy)
      if (r > max) {
        max = r
        at = [x, y]
      }
    }
  }
  return { radius: (max * grid) / width, at }
}

// The share of pixels that differ visibly between two images of one size (1 when the sizes differ).
export function difference(a, b) {
  if (a.width !== b.width || a.height !== b.height) return 1
  let different = 0
  for (let i = 0; i < a.pixels.length; i += 3) {
    const d = Math.abs(a.pixels[i] - b.pixels[i]) + Math.abs(a.pixels[i + 1] - b.pixels[i + 1]) + Math.abs(a.pixels[i + 2] - b.pixels[i + 2])
    if (d > 48) different++
  }
  return different / (a.width * a.height)
}
