#!/usr/bin/env node
// May this pull request be merged? The facts that do not need judgement, for the merging agent (.claude/agents/merger.md,
// docs/development-cycle.md). Needs git and a signed-in GitHub CLI (gh).
//
//   node scripts/merge-gate.mjs <number>            prints the verdict as JSON
//   node scripts/merge-gate.mjs <number> --merge    the same, and merges when the verdict is "ready"
//
// Exit status: 0 ready (or merged), 1 blocked, 3 a person has to be asked, 2 the gate itself failed.

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const REPO = 'ArturSharafutdinov/PigeonDrop'
const root = path.resolve(import.meta.dirname, '..')

// What the device lab tests, the lab itself included. Documents and the unit tests cannot change what a watch shows.
const WATCH = /^(PigeonDrop|zepp-link|device-lab)\/(?!test\/|.*\.md$)/
const WATCH_PATHS = ['PigeonDrop', 'zepp-link', 'device-lab', ':(exclude)*.md', ':(exclude)*/test/*']
// Statements of a migration that only add. Everything else is for a person: a list of the dangerous ones always misses
// some way to write them. A deployment applies migrations at once.
const ONLY_ADDS = /^(CREATE\s+(TABLE|(UNIQUE\s+)?INDEX|TYPE|SEQUENCE|EXTENSION)|COMMENT\s+ON|DROP\s+INDEX)\b/i
const ALTER_TABLE = /^ALTER\s+TABLE\s+(IF\s+EXISTS\s+)?(ONLY\s+)?[\w."]+\s+/i
// The same for the actions of an ALTER TABLE.
const HARMLESS_ACTION = /^(ADD\b|DROP\s+CONSTRAINT\b|VALIDATE\s+CONSTRAINT\b|ALTER\s+(COLUMN\s+)?[\w"]+\s+(SET|DROP)\s+(NOT\s+NULL|DEFAULT)\b)/i

// Files that guard the project. A change here is legitimate most of the time, so the agent has to read it.
const GUARDS = /^(\.github\/|\.claude\/|scripts\/|CLAUDE\.md$|docs\/development-cycle\.md$|backend\/internal\/(auth|config)|backend\/migrations\/|backend\/Dockerfile$)/

// The part of a migration that a deployment runs: up to the "Down" section, without comments and the text in quotes.
// A file that goes up again after its "Down" section is taken whole.
export const upPart = (sql) => {
  const parts = sql.split(/^--\s*\+goose\s+Down\b/m)
  const up = parts.length === 2 && !/\+goose\s+Up\b/i.test(parts[1]) ? parts[0] : sql
  return up.replace(/'(?:[^']|'')*'|"(?:[^"]|"")*"|--[^\r\n]*/g, (found) => (found.startsWith('--') ? '' : found[0] + found[0]))
}

// Quoting that upPart does not understand, so what follows it may be hidden: E'...', $$...$$, /* ... */, an open quote.
const unreadable = (up) => /\/\*|\$|\bE''/i.test(up) || /['"]/.test(up.replace(/''|""/g, ''))

const withoutParentheses = (s) => {
  const shorter = s.replace(/\([^()]*\)/g, ' ')
  return shorter === s ? s : withoutParentheses(shorter)
}

function onlyAdds(statement) {
  const s = withoutParentheses(statement)
  if (ALTER_TABLE.test(s)) return s.replace(ALTER_TABLE, '').split(',').every((action) => HARMLESS_ACTION.test(action.trim()))
  // CREATE TABLE ... AS runs a query, and a query can delete.
  return ONLY_ADDS.test(s) && !(/^CREATE\s+TABLE/i.test(s) && /\bAS\b/i.test(s))
}

export function mayLoseData(sql) {
  const up = upPart(sql)
  const statements = up.split(';').map((s) => s.trim()).filter(Boolean)
  return unreadable(up) || !statements.every(onlyAdds)
}

// facts: { pr (gh pr view), hasMain, files: [path], migrations: [{ file, sql }], lab: a passing report for this code or null }
export function judge({ pr, hasMain, files, migrations, lab }) {
  const blocked = []
  const ask = []
  if (pr.state !== 'OPEN') blocked.push(`the pull request is ${pr.state.toLowerCase()}`)
  if (pr.isDraft) blocked.push('it is a draft')
  if (pr.baseRefName !== 'main') blocked.push(`it goes into ${pr.baseRefName}, not main`)
  if (pr.mergeable !== 'MERGEABLE') blocked.push(`GitHub says it is ${pr.mergeable.toLowerCase()}`)
  if (!hasMain) blocked.push('it does not contain the newest main: what was tested is not what would be merged')

  const checks = (pr.statusCheckRollup ?? []).map((c) => ({ name: c.name ?? c.context, result: c.conclusion || c.state || c.status }))
  if (!checks.some((c) => c.result === 'SUCCESS')) blocked.push('no CI check has passed')
  for (const c of checks) if (!['SUCCESS', 'SKIPPED', 'NEUTRAL'].includes(c.result)) blocked.push(`CI: ${c.name} is ${String(c.result).toLowerCase()}`)

  if (files.length === 0) blocked.push('it changes nothing')
  const needsLab = files.some((f) => WATCH.test(f))
  if (needsLab && !lab) blocked.push('there is no complete, passing device lab report for this code')

  if (pr.isCrossRepository) ask.push('it comes from a fork: somebody outside the project wrote it')
  for (const { file, sql } of migrations) if (mayLoseData(sql)) ask.push(`${file} can delete or overwrite stored data`)

  return {
    verdict: blocked.length > 0 ? 'blocked' : ask.length > 0 ? 'ask' : 'ready',
    ...{ number: pr.number, title: pr.title, head: pr.headRefOid, blocked, ask },
    readCarefully: files.filter((f) => GUARDS.test(f)),
    deploys: files.filter((f) => /^(backend|stt|\.github\/scripts)\//.test(f)).length > 0,
    lab: needsLab ? (lab?.file ?? null) : 'not needed',
  }
}

// A report counts when it is complete and passed, was made from committed files, and nothing it covers has changed since.
export const labReportCounts = (report, unchangedSince) =>
  report.summary?.status === 'pass' && report.complete === true && report.app?.modified === false && unchangedSince(report.app.commit)

const run = (command, ...args) => execFileSync(command, args, { cwd: root, encoding: 'utf8', maxBuffer: 1 << 26, stdio: ['ignore', 'pipe', 'pipe'] }).trim()
const succeeds = (...args) => {
  try {
    run('git', ...args)
    return true
  } catch {
    return false
  }
}

function findLabReport(head) {
  const out = path.join(root, 'device-lab', 'out')
  for (const name of fs.existsSync(out) ? fs.readdirSync(out) : []) {
    const file = path.join(out, name, 'report.json')
    if (!fs.existsSync(file)) continue
    const report = JSON.parse(fs.readFileSync(file, 'utf8'))
    if (labReportCounts(report, (commit) => succeeds('diff', '--quiet', commit, head, '--', ...WATCH_PATHS))) return { file: path.relative(root, file), commit: report.app.commit }
  }
  return null
}

function main() {
  const [number, ...options] = process.argv.slice(2)
  if (!/^\d+$/.test(number ?? '') || options.some((o) => o !== '--merge')) throw new Error('usage: merge-gate.mjs <pull request number> [--merge]')
  const fields = 'number,title,state,isDraft,baseRefName,headRefOid,mergeable,isCrossRepository,statusCheckRollup'
  const pr = JSON.parse(run('gh', 'pr', 'view', number, '-R', REPO, '--json', fields))
  run('git', 'fetch', '--quiet', 'origin', 'main', `pull/${number}/head`)
  const head = pr.headRefOid
  const files = run('git', 'diff', '--name-only', '--no-renames', `origin/main...${head}`).split('\n').filter(Boolean)
  const migrations = files
    .filter((f) => /^backend\/migrations\/.*\.sql$/.test(f) && succeeds('cat-file', '-e', `${head}:${f}`))
    .map((file) => ({ file, sql: run('git', 'show', `${head}:${file}`) }))
  const result = judge({ pr, files, migrations, hasMain: succeeds('merge-base', '--is-ancestor', 'origin/main', head), lab: findLabReport(head) })

  if (options.includes('--merge') && result.verdict === 'ready') {
    // Only this commit: a push that came in after the checks makes GitHub refuse.
    run('gh', 'pr', 'merge', number, '-R', REPO, '--merge', '--match-head-commit', head)
    result.merged = true
  }
  console.log(JSON.stringify(result, null, 2))
  return { ready: 0, blocked: 1, ask: 3 }[result.verdict]
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  try {
    process.exitCode = main()
  } catch (error) {
    console.error(String(error.stderr || error.message).trim())
    process.exitCode = 2
  }
}
