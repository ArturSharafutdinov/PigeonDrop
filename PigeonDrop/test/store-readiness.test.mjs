// What the Zepp store checks in a package and the app can get wrong without anything else failing: the manifest's names and
// languages, and the shape of the icon (docs/publishing.md has the rules and where they come from).

import fs from 'node:fs'
import zlib from 'node:zlib'

let failures = 0
const ok = (cond, msg) => { console.log((cond ? '  ok   ' : '  FAIL ') + msg); if (!cond) failures++ }
const read = (path) => fs.readFileSync(new URL(path, import.meta.url))

// The alpha channel of an 8-bit RGBA PNG that is not interlaced, as rows of numbers.
function alphaOf(png) {
  const width = png.readUInt32BE(16), height = png.readUInt32BE(20)
  if (png[24] !== 8 || png[25] !== 6 || png[28] !== 0) throw new Error('expected an 8-bit RGBA PNG, not interlaced')
  const parts = []
  for (let at = 8; at < png.length; at += 12 + png.readUInt32BE(at)) if (png.toString('latin1', at + 4, at + 8) === 'IDAT') parts.push(png.subarray(at + 8, at + 8 + png.readUInt32BE(at)))
  const raw = zlib.inflateSync(Buffer.concat(parts)), stride = width * 4
  let above = new Uint8Array(stride)
  return Array.from({ length: height }, (_, y) => {
    const filter = raw[y * (stride + 1)], row = Uint8Array.from(raw.subarray(y * (stride + 1) + 1, (y + 1) * (stride + 1)))
    for (let i = 0; i < stride; i++) {
      const a = i < 4 ? 0 : row[i - 4], b = above[i], c = i < 4 ? 0 : above[i - 4]
      const pa = Math.abs(b - c), pb = Math.abs(a - c), pc = Math.abs(a + b - 2 * c)
      row[i] += [0, a, b, (a + b) >> 1, pa <= pb && pa <= pc ? a : pb <= pc ? b : c][filter]
    }
    above = row
    return Array.from({ length: width }, (_, x) => row[x * 4 + 3])
  })
}

// A full circle with nothing outside it: transparent beyond `radius` + 1 px, opaque within `radius` - 1.5 px.
function isCircle(alpha, radius) {
  const middle = (alpha.length - 1) / 2
  return alpha.every((row, y) => row.every((value, x) => {
    const distance = Math.hypot(x - middle, y - middle)
    return distance > radius + 1 ? value === 0 : distance < radius - 1.5 ? value === 255 : true
  }))
}

console.log('1. the manifest')
{ const manifest = JSON.parse(read('../app.json'))
  const names = [manifest.app.appName, manifest.app.vender, ...Object.values(manifest.i18n).map((l) => l.appName)]
  ok(names.every((n) => n && !/zepp|amazfit/i.test(n)), 'no name uses the brands the store forbids -> ' + names.join(' | '))
  ok(new Set([manifest.app.appName, ...Object.values(manifest.i18n).map((l) => l.appName)]).size === 1, 'the app has one name in every language')
  ok(manifest.defaultLanguage === 'en-US' && 'en-US' in manifest.i18n && 'ru-RU' in manifest.i18n, 'English by default, and Russian')
  ok(manifest.permissions.join() === 'device:os.mic', 'only the microphone is asked for') }

console.log('2. the icons')
{ const watch = alphaOf(read('../assets/default.r/icon.png')), store = alphaOf(read('../../docs/store/icon-240.png'))
  ok(watch.length === 248 && watch[0].length === 248, 'the watch icon is 248 x 248')
  ok(isCircle(watch, 120), '...a 240 px circle with a transparent margin of 4 px')
  ok(store.length === 240 && store[0].length === 240, 'the store icon is 240 x 240')
  ok(isCircle(store, 120), '...a circle that fills it, transparent outside') }

console.log('3. the listing')
{ const dir = new URL('../../docs/store/', import.meta.url)
  const shots = fs.readdirSync(new URL('screenshots/', dir))
  for (const language of ['en', 'ru']) {
    const own = shots.filter((name) => name.startsWith(language + '-'))
    ok(own.length >= 3, `three screenshots or more in "${language}"`)
    ok(own.every((name) => { const alpha = alphaOf(fs.readFileSync(new URL('screenshots/' + name, dir))); return alpha.length === 360 && alpha[0].length === 360 && isCircle(alpha, 180) }), '...360 x 360, a circle, transparent outside')
  }
  // A blank that is in one language only is a sentence that was changed in one language only.
  const blanks = (name) => fs.readFileSync(new URL(name, dir), 'utf8').split('\n').slice(4).join('\n').match(/\{\{\w+\}\}/g).sort().join()
  for (const text of ['listing', 'privacy']) ok(blanks(text + '.en.md') === blanks(text + '.ru.md'), `${text}: the same blanks in both languages`) }

process.exit(failures ? 1 : 0)
