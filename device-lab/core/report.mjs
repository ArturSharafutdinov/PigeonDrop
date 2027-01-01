// The result of a run: report.json for programs and agents (the format is described in docs/device-lab.md; raise
// SCHEMA_VERSION when a field changes its meaning or goes away) and index.html with the screenshots for people.

import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'

const SCHEMA_VERSION = 1

// One finding per thing that is wrong, however many models and languages show it. Its id is the same in the next run,
// so a fixed problem can be seen to be gone.
export function findings(runs) {
  const found = new Map()
  for (const run of runs) {
    for (const check of run.checks.filter((c) => c.status === 'fail')) {
      const id = crypto.createHash('sha256').update(`${run.scenario}\0${check.id}`).digest('hex').slice(0, 10)
      if (!found.has(id)) {
        found.set(id, { id, scenario: run.scenario, title: run.title, check: check.id, expected: check.expected, steps: run.steps.slice(0, check.step), seen: [] })
      }
      found.get(id).seen.push({
        ...{ model: run.model, language: run.language, actual: check.actual, log: run.log },
        // the last picture taken by then, else the first one after
        screenshot: (run.screenshots.findLast((s) => s.step <= check.step) ?? run.screenshots[0])?.file,
      })
    }
  }
  return [...found.values()]
}

export function summarize(runs) {
  const count = (status) => runs.filter((r) => r.status === status).length
  const result = { total: runs.length, pass: count('pass'), fail: count('fail'), error: count('error') }
  // Errors of the lab are not a pass: what was not checked is not known to work.
  return { status: result.fail > 0 ? 'fail' : result.error > 0 || result.total === 0 ? 'error' : 'pass', ...result }
}

export function makeReport({ app, platform, models, runs, commit, sourceHash, startedAt, complete }) {
  const order = (run) => models.findIndex((m) => m.id === run.model)
  const sorted = [...runs].sort((a, b) => order(a) - order(b)) // runs of one model stay in the order they were made
  return {
    schemaVersion: SCHEMA_VERSION,
    app: { name: app.name, version: app.version, ...commit, sourceHash },
    platform: platform.name,
    startedAt: startedAt.toISOString(),
    seconds: Math.round((Date.now() - startedAt) / 1000),
    complete, // false: only some of the models, languages or scenarios were asked for
    summary: summarize(runs),
    findings: findings(sorted),
    models: models.map(({ id, name, screen, keys, system }) => ({ id, name, screen, keys, system })),
    notCovered: [...platform.notCovered, ...platform.withoutImage.map((m) => `${m.name}: ${m.reason}`)],
    runs: sorted,
  }
}

export function writeReport(report, out) {
  fs.writeFileSync(path.join(out, 'report.json'), JSON.stringify(report, null, 2) + '\n')
  fs.writeFileSync(path.join(out, 'index.html'), page(report))
}

const escape = (value) => String(value ?? '').replace(/[&<>"]/g, (c) => `&#${c.charCodeAt(0)};`)

function page(report) {
  const { app, summary, models, runs } = report
  const scenarios = [...new Map(runs.map((r) => [r.scenario, r.title]))]
  const languages = [...new Set(runs.map((r) => r.language))]
  const at = (model, language, scenario) => runs.find((r) => r.model === model && r.language === language && r.scenario === scenario)
  const anchor = (r) => `${r.model}-${r.language}-${r.scenario}`

  const cell = (run) => (run ? `<td class="${run.status}"><a href="#${anchor(run)}">${run.status}</a></td>` : '<td class="none">–</td>')
  const table = `<table><tr><th>Scenario</th>${models.map((m) => `<th colspan="${languages.length}">${escape(m.name)}<br><small>${m.screen} px, ${m.keys.length} keys</small></th>`).join('')}</tr>
<tr><th></th>${models.map(() => languages.map((l) => `<th>${l}</th>`).join('')).join('')}</tr>
${scenarios.map(([id, title]) => `<tr><th title="${escape(id)}">${escape(title)}</th>${models.map((m) => languages.map((l) => cell(at(m.id, l, id))).join('')).join('')}</tr>`).join('\n')}</table>`

  const finding = (f) => `<section class="finding"><h3>${escape(f.title)}: ${escape(f.check)} <code>${f.id}</code></h3>
<p>Expected: <q>${escape(f.expected)}</q></p><p>Steps: ${f.steps.map(escape).join(' → ') || 'open the app'}</p>
<ul>${f.seen.map((s) => `<li>${escape(s.model)}, ${s.language}: <q>${escape(s.actual)}</q></li>`).join('')}</ul>
${[...new Set(f.seen.map((s) => s.screenshot).filter(Boolean))].slice(0, 4).map((s) => `<img loading="lazy" src="${escape(s)}" alt="">`).join('')}</section>`

  const detail = (r) => `<details id="${anchor(r)}"><summary><b class="${r.status}">${r.status}</b> ${escape(r.model)}, ${r.language}: ${escape(r.title)} <small>${r.seconds} s</small></summary>
${r.error ? `<pre>${escape(r.error)}</pre>` : ''}${r.retries?.length ? `<p>Repeated on a new watch because of the lab: ${r.retries.map(escape).join('; ')}</p>` : ''}<p>${r.steps.map(escape).join(' → ')}</p>
<ul>${r.checks.map((c) => `<li class="${c.status}">${escape(c.id)}${c.status === 'fail' ? `: expected <q>${escape(c.expected)}</q>, got <q>${escape(c.actual)}</q>` : ''}</li>`).join('')}</ul>
<div>${r.screenshots.map((s) => `<figure><img loading="lazy" src="${escape(s.file)}" alt=""><figcaption>${escape(s.name)}</figcaption></figure>`).join('')}</div>${r.log ? `<p><a href="${escape(r.log)}">log</a></p>` : ''}</details>`

  return `<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>${escape(app.name)}: device lab</title>
<style>
:root { color-scheme: light dark; --pass: #1a7f37; --fail: #cf222e; --error: #9a6700 }
@media (prefers-color-scheme: dark) { :root { --pass: #3fb950; --fail: #ff7b72; --error: #d29922 } }
body { font: 15px/1.5 system-ui, sans-serif; max-width: 1200px; margin: 2rem auto; padding: 0 1rem }
.table { overflow-x: auto } table { border-collapse: collapse } th, td { border: 1px solid #8886; padding: .3rem .6rem } tr > th:first-child { text-align: left; font-weight: normal }
.pass, .pass a { color: var(--pass) } .fail, .fail a { color: var(--fail) } .error, .error a { color: var(--error) } .none { opacity: .4 } td { text-align: center }
q { white-space: pre-wrap } pre { white-space: pre-wrap; overflow-wrap: anywhere } .finding { border-left: 3px solid var(--fail); padding-left: 1rem; margin: 1.5rem 0 }
img { width: 200px; border-radius: 50%; margin: .3rem } figure { display: inline-block; margin: .5rem; text-align: center } details { margin: .4rem 0 } small { opacity: .7 }
</style>
<h1>${escape(app.name)} ${escape(app.version)}: <span class="${summary.status}">${summary.status}</span></h1>
<p>${summary.pass} passed, ${summary.fail} failed, ${summary.error} not run because of the lab. ${escape(report.platform)}, commit ${escape(app.commit)}${app.modified ? ' with changes' : ''}, ${escape(report.startedAt)}, ${Math.round(report.seconds / 60)} min.${report.complete ? '' : ' <b>Not the full set of checks.</b>'}</p>
<h2>Findings (${report.findings.length})</h2>${report.findings.map(finding).join('\n') || '<p>None.</p>'}
<h2>Results</h2><div class="table">${table}</div>
<h2>Not covered: to be checked on a real watch</h2><ul>${report.notCovered.map((n) => `<li>${escape(n)}</li>`).join('')}</ul>
<h2>Details</h2>${runs.map(detail).join('\n')}
<script>addEventListener('hashchange', open); open(); function open() { const d = location.hash && document.getElementById(decodeURIComponent(location.hash.slice(1))); if (d) { d.open = true; d.scrollIntoView() } }</script>
</html>
`
}
