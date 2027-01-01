// Builds the app for the lab: in a copy, never in the working tree, with the example configuration, never with the
// person's own config.js. A variant says which modules of the watch are replaced by the lab's (shims/).

import { execFile } from 'node:child_process'
import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { promisify } from 'node:util'
import { unpack, zeusScript } from './setup.mjs'

const run = promisify(execFile)
const SHIMS = path.join(import.meta.dirname, 'shims')

// app.source: the folders to copy; app.project: the one with app.json; app.configure: [template, file] to fill in.
// Returns { sourceHash, packages } with packages[variant] = [{ devices: [deviceSource], deviceZip, sideService }].
export async function build(app, variants, out, log) {
  const files = await sourceFiles(app)
  const hash = crypto.createHash('sha256')
  for (const file of files) hash.update(file + '\0').update(fs.readFileSync(path.join(app.root, file)))
  const packages = {}
  await Promise.all(
    Object.entries(variants).map(async ([name, shims]) => {
      packages[name] = await buildVariant(app, files, shims, path.join(out, name))
      log(`built: ${name}`)
    }),
  )
  return { sourceHash: hash.digest('hex').slice(0, 16), packages }
}

// Everything git knows or would add: the working tree as it is, without ignored files (config.js, dist, node_modules).
async function sourceFiles(app) {
  const { stdout } = await run('git', ['ls-files', '-z', '--cached', '--others', '--exclude-standard', '--', ...app.source], { cwd: app.root })
  return [...new Set(stdout.split('\0'))].filter((f) => f && fs.existsSync(path.join(app.root, f))).sort()
}

async function buildVariant(app, files, shims, target) {
  fs.rmSync(target, { recursive: true, force: true })
  const project = path.join(target, app.project)
  for (const file of files) {
    fs.mkdirSync(path.dirname(path.join(target, file)), { recursive: true })
    fs.copyFileSync(path.join(app.root, file), path.join(target, file))
  }
  const [template, config] = app.configure
  fs.copyFileSync(path.join(project, template), path.join(project, config))

  if (shims.length > 0) {
    const lab = path.join(project, 'lab')
    fs.cpSync(SHIMS, lab, { recursive: true })
    for (const file of files) {
      const copy = path.join(target, file)
      if (!file.startsWith(app.project + '/') || !file.endsWith('.js')) continue
      const before = fs.readFileSync(copy, 'utf8')
      const after = shims.reduce((text, name) => {
        const from = path.relative(path.dirname(copy), path.join(lab, name)).replaceAll('\\', '/')
        return text.replaceAll(`from '@zos/${name}'`, `from '${from.startsWith('.') ? from : './' + from}'`)
      }, before)
      if (after !== before) fs.writeFileSync(copy, after)
    }
  }

  const building = run(process.execPath, [zeusScript(), 'build'], { cwd: project, maxBuffer: 1 << 26 })
  building.child.stdin.end() // a question of the CLI gets no answer instead of waiting for one
  const { stdout, stderr } = await building
  const dist = path.join(project, 'dist')
  const zab = fs.existsSync(dist) && fs.readdirSync(dist).find((f) => f.endsWith('.zab'))
  if (!zab) throw new Error('zeus build made no package:\n' + (stdout + stderr).slice(-3000))

  const unpacked = path.join(target, 'unpacked')
  await unpack(path.join(dist, zab), unpacked)
  const packages = []
  for (const zpk of fs.readdirSync(unpacked).filter((f) => f.endsWith('.zpk'))) {
    const dir = path.join(unpacked, zpk + '.d')
    await unpack(path.join(unpacked, zpk), dir)
    await unpack(path.join(dir, 'device.zip'), path.join(dir, 'device'))
    await unpack(path.join(dir, 'app-side.zip'), path.join(dir, 'side'))
    const manifest = JSON.parse(fs.readFileSync(path.join(dir, 'device', 'app.json'), 'utf8'))
    packages.push({
      devices: manifest.platforms.map((p) => p.deviceSource),
      deviceZip: path.join(dir, 'device.zip'),
      sideService: path.join(dir, 'side', 'app-side.js'),
    })
  }
  return packages
}
