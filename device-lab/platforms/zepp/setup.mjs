// Downloads what the lab needs from Zepp's own servers, checks it against the hashes in models.json and unpacks it
// into the lab's cache: the emulator (out of the installer of the Zepp OS Simulator, which is unpacked and never run)
// and one image of the watch's system per model. Nothing of it may be committed or passed on: it is Zepp's software.

import { exec, execFile } from 'node:child_process'
import crypto from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { promisify } from 'node:util'
import { path7za } from '7zip-bin'
import catalog from './models.json' with { type: 'json' }

const run = promisify(execFile)
// The version CI builds the app with (.github/workflows/ci.yml). It is installed into the cache and not listed in
// package.json: its old dependencies would otherwise be this project's to keep free of known vulnerabilities.
const ZEUS = '@zeppos/zeus-cli@1.9.3'
const PARTS = 6 // one connection to the server is slow

export const cacheDir = () => process.env.DEVICE_LAB_CACHE || path.join(os.homedir(), '.cache', 'device-lab')

function simulator() {
  const key = `${process.platform}-${process.arch}`
  const found = catalog.simulator[key]
  if (!found) throw new Error(`the Zepp adapter does not support ${key} yet (only: ${Object.keys(catalog.simulator).join(', ')})`)
  return found
}

const folder = (item) => path.join(cacheDir(), 'zepp', item.sha256.slice(0, 16))
const ready = (item) => fs.existsSync(path.join(folder(item), 'ready'))

export const emulatorBinary = () => path.join(folder(simulator()), simulator().binary)
export const imageFolder = (model) => path.join(folder(model.image), model.image.folder)
const zeusFolder = () => path.join(cacheDir(), 'zepp', 'zeus-cli-' + ZEUS.split('@').pop())
export const zeusScript = () => path.join(zeusFolder(), process.platform === 'win32' ? '' : 'lib', 'node_modules', '@zeppos', 'zeus-cli', 'bin', 'main.js')

// What `setup` still has to fetch, as names for a message.
export function missing(models) {
  const items = [...new Set([simulator(), ...models.map((m) => m.image)])].filter((item) => !ready(item))
  return [...items.map((item) => item.url.split('/').pop()), ...(fs.existsSync(zeusScript()) ? [] : [ZEUS])]
}

export async function setup(models, log) {
  if (!fs.existsSync(zeusScript())) {
    log(`installing ${ZEUS}`)
    fs.mkdirSync(zeusFolder(), { recursive: true })
    // --global: this version finds its own modules only in the layout of a global installation, here with the cache as the
    // place. npm is a script on Windows, which only a shell can start; the folder is the only part that is not a constant.
    await promisify(exec)(`npm install --global --no-audit --no-fund --prefix "${zeusFolder()}" ${ZEUS}`, { maxBuffer: 1 << 26 })
  }
  for (const item of [simulator(), ...models.map((m) => m.image)]) {
    if (ready(item)) continue
    const target = folder(item)
    const file = path.join(target, 'download')
    fs.mkdirSync(target, { recursive: true })
    if (!(fs.existsSync(file) && fs.statSync(file).size === item.size)) {
      log(`downloading ${item.url.split('/').pop()} (${Math.round(item.size / 1e6)} MB)`)
      await download(item, file)
    }
    const hash = crypto.createHash('sha256')
    for await (const piece of fs.createReadStream(file)) hash.update(piece)
    const sha256 = hash.digest('hex')
    if (sha256 !== item.sha256) {
      fs.rmSync(file)
      throw new Error(`${item.url} is not the file this lab was written for (sha256 ${sha256})`)
    }
    await unpack(file, target)
    fs.rmSync(file)
    fs.writeFileSync(path.join(target, 'ready'), item.url + '\n')
  }
}

async function download({ url, size }, file) {
  const handle = await fs.promises.open(file, 'w')
  try {
    const length = Math.ceil(size / PARTS)
    await Promise.all(
      Array.from({ length: PARTS }, async (_, i) => {
        let at = i * length
        const end = Math.min(size, at + length) - 1
        for (let attempt = 1; at <= end; attempt++) {
          try {
            const response = await fetch(url, { headers: { Range: `bytes=${at}-${end}` } })
            if (response.status !== 206) throw new Error(`${url}: status ${response.status}`)
            for await (const piece of response.body) {
              await handle.write(piece, 0, piece.length, at)
              at += piece.length
            }
          } catch (error) {
            if (attempt === 4) throw error // the next attempt goes on where this one stopped
          }
        }
      }),
    )
  } finally {
    await handle.close()
  }
}

// 7-Zip reads the installers and all of Zepp's packages (.zab, .zpk, .zip).
export async function unpack(file, target) {
  await run(path7za, ['x', '-y', `-o${target}`, file], { maxBuffer: 1 << 26 })
}
