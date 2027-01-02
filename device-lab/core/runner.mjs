// Runs the scenarios on the models, several watches at a time, and collects the results. A scenario `fail`s when the
// app does something wrong; `error` means the lab itself could not do its work, which says nothing about the app.

import fs from 'node:fs'
import path from 'node:path'
import { encodePng } from './image.mjs'
import { Session, Stop } from './session.mjs'

const ATTEMPTS = 3 // for errors of the lab only: a failed check is never retried

// The scenarios of one model, in the order they are run: a language at a time.
export function plan(app, model, { languages = app.languages, only } = {}) {
  return languages.flatMap((language) =>
    app.scenarios
      .filter((scenario) => language === app.languages[0] || scenario.languages === 'all')
      .filter((scenario) => !only || only.includes(scenario.id))
      .filter((scenario) => !scenario.needsKey || model.keys.includes(scenario.needsKey))
      .map((scenario) => ({ scenario, language })),
  )
}

export async function runAll({ platform, app, models, packages, out, jobs, filter, log }) {
  const queue = [...models]
  const runs = []
  const worker = async () => {
    for (let model = queue.shift(); model; model = queue.shift()) runs.push(...(await runModel({ platform, app, model, packages, out, filter, log })))
  }
  await Promise.all(Array.from({ length: Math.min(jobs, models.length) }, worker))
  return runs
}

async function runModel({ platform, app, model, packages, out, filter, log }) {
  const runs = []
  let watch = null
  let boots = 0
  const stop = async () => {
    await watch?.stop().catch(() => {})
    watch = null
  }
  for (const { scenario, language } of plan(app, model, filter)) {
    let run
    const retries = [] // why the attempts before the last one did not count
    for (let attempt = 1; attempt <= ATTEMPTS; attempt++) {
      const started = Date.now()
      run = { model: model.id, language, scenario: scenario.id, title: scenario.title, status: 'error', attempt, steps: [], checks: [], screenshots: [] }
      try {
        if (!watch) {
          const logFile = path.join(out, `${model.id}-${++boots}.log`)
          watch = platform.createWatch({ model, packages, appId: app.appId, logFile })
          await watch.start()
        }
        await runScenario({ app, watch, scenario, language, out, run })
      } catch (error) {
        run.error = String(error.stack ?? error)
      }
      run.seconds = Math.round((Date.now() - started) / 100) / 10
      if (run.status !== 'pass' && watch) {
        run.log = `${model.id}-${language}-${scenario.id}.log`
        fs.writeFileSync(path.join(out, run.log), watch.lines().join('\n'))
      }
      if (run.status !== 'error') break
      if (attempt < ATTEMPTS) {
        retries.push(run.error.split('\n')[0])
        log(`again ${model.id} ${language} ${scenario.id}: ${run.error.split('\n')[0]}`)
      }
      await stop() // the next attempt, and the next scenario, get a fresh watch
    }
    run.retries = retries
    runs.push(run)
    log(`${run.status.padEnd(5)} ${model.id} ${language} ${scenario.id} (${run.seconds} s)${run.error ? ' ' + run.error.split('\n')[0] : ''}`)
    for (const c of run.checks.filter((c) => c.status === 'fail')) log(`        ${c.id}: expected ${JSON.stringify(c.expected)}, got ${JSON.stringify(c.actual)}`)
  }
  await stop()
  return runs
}

async function runScenario({ app, watch, scenario, language, out, run }) {
  const server = app.createServer()
  const save = (name, image) => {
    const file = ['shots', `${run.model}-${language}-${scenario.id}-${name.replace(/\W+/g, '-')}.png`].join('/')
    fs.mkdirSync(path.join(out, 'shots'), { recursive: true })
    fs.writeFileSync(path.join(out, file), encodePng(image))
    return file
  }
  const session = new Session({ watch, app, language, server, save })
  session.connectPhone = () => watch.connectPhone({ fetch: server.fetch, settings: server.settings })
  session.restartWith = async (variant) => {
    await watch.reset({ variant, language })
    await session.connectPhone()
    await watch.openApp()
  }
  Object.assign(run, { steps: session.steps, checks: session.checks, screenshots: session.screenshots })

  await session.restartWith(scenario.variant ?? 'lab')
  let stopped = false
  try {
    await scenario.run(session)
  } catch (error) {
    if (!(error instanceof Stop)) throw error
    stopped = true
    await session.shot('where it stopped') // what the person would have seen
  }
  const errors = watch.errors()
  session.check('no uncaught errors in the app', errors.length === 0, { expected: 'none', actual: errors.slice(0, 5).join('\n') })
  const failed = stopped || session.checks.some((c) => c.status === 'fail')
  // A failure on a broken watch says nothing about the app. (A pass does: what had to happen has happened.)
  const fault = failed && watch.fault()
  if (fault) throw new Error(fault)
  run.status = failed ? 'fail' : 'pass'
}
