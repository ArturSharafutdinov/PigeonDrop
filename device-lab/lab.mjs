#!/usr/bin/env node
// The device lab: installs an app on emulated watches, uses it as a person would and writes a report.
// See docs/device-lab.md.

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { parseArgs } from 'node:util'
import { runAll } from './core/runner.mjs'
import { makeReport, writeReport } from './core/report.mjs'

const USAGE = `Usage: node lab.mjs <command> [options]

  setup      download the emulator and the images of the watches (about 1.1 GB for all models, 2.5 GB unpacked)
  run        build the app, run the scenarios, write out/<time>/report.json and index.html
  list       the models and scenarios

Options:
  --set quick|full       quick: one model per kind of screen and keys; full (the default): every model
  --models a,b           only these models
  --languages en,ru      only these languages
  --scenarios a,b        only these scenarios
  --jobs N               watches at a time (default: one per two processor threads, at most 6)
  --out DIR              where to write the report

Exit status of run: 0 everything passed, 1 the app failed a check, 2 the lab could not do its work.`

// More platforms and apps are added here.
const PLATFORMS = { zepp: async () => (await import('./platforms/zepp/index.mjs')).platform }
const APPS = { pigeondrop: async () => (await import('./apps/pigeondrop/index.mjs')).app }

const list = (value) => value?.split(',').map((v) => v.trim()).filter(Boolean)

function choose(all, wanted, what) {
  const unknown = wanted?.filter((id) => !all.includes(id)) ?? []
  if (unknown.length > 0) throw new Error(`unknown ${what}: ${unknown.join(', ')} (there are: ${all.join(', ')})`)
  return wanted ?? all
}

async function main() {
  const { values, positionals } = parseArgs({
    allowPositionals: true,
    options: {
      ...Object.fromEntries(['models', 'languages', 'scenarios', 'jobs', 'out'].map((name) => [name, { type: 'string' }])),
      set: { type: 'string', default: 'full' },
      platform: { type: 'string', default: 'zepp' },
      app: { type: 'string', default: 'pigeondrop' },
      help: { type: 'boolean', short: 'h' },
    },
  })
  const command = positionals[0]
  if (values.help || !['setup', 'run', 'list'].includes(command)) {
    console.log(USAGE)
    return values.help ? 0 : 2
  }
  if (!['quick', 'full'].includes(values.set)) throw new Error('--set is quick or full')
  const platform = await PLATFORMS[choose(Object.keys(PLATFORMS), [values.platform], 'platform')[0]]()
  const app = await APPS[choose(Object.keys(APPS), [values.app], 'app')[0]]()

  const wanted = choose(platform.models.map((m) => m.id), list(values.models), 'model')
  const models = platform.models.filter((m) => wanted.includes(m.id) && (values.models || values.set === 'full' || m.quick))
  const languages = choose(app.languages, list(values.languages), 'language')
  const only = choose(app.scenarios.map((s) => s.id), list(values.scenarios), 'scenario')

  if (command === 'list') {
    for (const m of platform.models) console.log(`${m.id.padEnd(14)} ${m.name}, ${m.screen} px, keys: ${m.keys.join(', ')}${m.quick ? '  [quick]' : ''}`)
    console.log()
    for (const s of app.scenarios) console.log(`${s.id.padEnd(22)} ${s.title}`)
    return 0
  }
  if (command === 'setup') {
    await platform.setup(models, console.log)
    console.log('ready')
    return 0
  }

  const missing = platform.missing(models)
  if (missing.length > 0) throw new Error(`not downloaded yet: ${missing.join(', ')}. Run: node lab.mjs setup`)
  const startedAt = new Date()
  const out = path.resolve(values.out ?? path.join(import.meta.dirname, 'out', startedAt.toISOString().slice(0, 19).replace(/\D/g, '-')))
  fs.mkdirSync(out, { recursive: true })
  const commit = commitOf(app) // now: the sources may be edited while the run goes on
  const { packages, sourceHash } = await platform.build(app, path.join(out, 'build'), console.log)
  const jobs = Number(values.jobs) || Math.max(1, Math.min(6, Math.floor(os.availableParallelism() / 2)))
  const runs = await runAll({ platform, app, models, packages, out, jobs, filter: { languages, only }, log: console.log })
  fs.rmSync(path.join(out, 'build'), { recursive: true, force: true })

  const complete = values.set === 'full' && !values.models && !values.languages && !values.scenarios
  const report = makeReport({ app, platform, models, runs, commit, sourceHash, startedAt, complete })
  writeReport(report, out)
  for (const f of report.findings) console.log(`\n[${f.id}] ${f.scenario}: ${f.check}\n  ${[...new Set(f.seen.map((s) => `${s.model}/${s.language}`))].join(', ')}\n  expected: ${f.expected}\n  actual:   ${f.seen[0].actual}`)
  const { status, pass, fail, error } = report.summary
  console.log(`\n${status}: ${pass} passed, ${fail} failed, ${error} errors of the lab, ${report.seconds} s\n${path.join(out, 'index.html')}`)
  return { pass: 0, fail: 1, error: 2 }[status]
}

function commitOf(app) {
  const git = (...args) => execFileSync('git', args, { cwd: app.root, encoding: 'utf8' }).trim()
  return { commit: git('rev-parse', '--short=12', 'HEAD'), modified: git('status', '--porcelain', '--', ...app.source, 'device-lab') !== '' }
}

main().then(
  (code) => process.exit(code),
  (error) => {
    console.error(error.message)
    process.exit(2)
  },
)
