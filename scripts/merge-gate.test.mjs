import assert from 'node:assert/strict'
import { test } from 'node:test'
import { judge, labReportCounts, upPart } from './merge-gate.mjs'

const green = [{ name: 'Watch app', conclusion: 'SUCCESS' }, { name: 'Go backend', conclusion: 'SKIPPED' }]
const pr = (over) => ({ number: 1, title: 't', state: 'OPEN', isDraft: false, baseRefName: 'main', headRefOid: 'abc', mergeable: 'MERGEABLE', isCrossRepository: false, statusCheckRollup: green, ...over })
const facts = (over) => ({ pr: pr(), hasMain: true, files: ['docs/api.md'], migrations: [], lab: null, ...over })
const verdict = (over) => judge(facts(over)).verdict

test('a green change of the documents is ready without the lab', () => assert.equal(verdict(), 'ready'))

test('the watch app needs a passing lab report; its tests and documents do not', () => {
  assert.equal(verdict({ files: ['PigeonDrop/page/index.js'] }), 'blocked')
  assert.equal(verdict({ files: ['zepp-link/side/forward.js'] }), 'blocked')
  assert.equal(verdict({ files: ['PigeonDrop/page/index.js'], lab: { file: 'x' } }), 'ready')
  assert.equal(verdict({ files: ['PigeonDrop/test/a.test.mjs', 'device-lab/README.md'] }), 'ready')
})

test('only a complete passing report of committed and unchanged code counts', () => {
  const report = (over) => ({ summary: { status: 'pass' }, complete: true, app: { commit: 'a', modified: false }, ...over })
  const same = () => true
  assert.equal(labReportCounts(report(), same), true)
  assert.equal(labReportCounts(report(), () => false), false)
  assert.equal(labReportCounts(report({ complete: false }), same), false)
  assert.equal(labReportCounts(report({ summary: { status: 'error' } }), same), false)
  assert.equal(labReportCounts(report({ app: { commit: 'a', modified: true } }), same), false)
})

test('anything that is not a finished green CI blocks', () => {
  for (const statusCheckRollup of [[], null, [{ name: 'a', conclusion: 'SKIPPED' }], [...green, { name: 'b', conclusion: 'FAILURE' }], [...green, { name: 'b', conclusion: '', status: 'IN_PROGRESS' }], [...green, { name: 'b', conclusion: 'CANCELLED' }]]) {
    assert.equal(verdict({ pr: pr({ statusCheckRollup }) }), 'blocked', JSON.stringify(statusCheckRollup))
  }
})

test('the state of the pull request', () => {
  for (const over of [{ state: 'MERGED' }, { isDraft: true }, { baseRefName: 'other' }, { mergeable: 'CONFLICTING' }, { mergeable: 'UNKNOWN' }]) assert.equal(verdict({ pr: pr(over) }), 'blocked', JSON.stringify(over))
  assert.equal(verdict({ hasMain: false }), 'blocked')
  assert.equal(verdict({ files: [] }), 'blocked')
})

test('a migration that can lose data is for a person, one that adds is not', () => {
  const ask = (sql) => verdict({ files: ['backend/migrations/1.sql'], migrations: [{ file: 'backend/migrations/1.sql', sql }] })
  for (const sql of ['DROP TABLE a;', 'alter table a drop column b;', 'DELETE FROM a;', 'truncate a;', 'UPDATE a SET b = 1;', 'ALTER TABLE a ALTER COLUMN b TYPE int;']) assert.equal(ask(sql), 'ask', sql)
  assert.equal(ask('-- +goose Up\nCREATE TABLE a (b int);\n-- +goose Down\nDROP TABLE a;'), 'ready', 'undoing a migration is not what a deployment does')
  assert.equal(ask('CREATE TABLE a (b int); -- DROP TABLE is for later'), 'ready')
  assert.equal(upPart('a\n-- +goose Down\nb').trim(), 'a')
})

test('a fork is for a person; blocked wins over asking', () => {
  assert.equal(verdict({ pr: pr({ isCrossRepository: true }) }), 'ask')
  assert.equal(verdict({ pr: pr({ isCrossRepository: true, isDraft: true }) }), 'blocked')
})

test('the files that guard the project are pointed out, and so is a deployment', () => {
  const r = judge(facts({ files: ['.github/workflows/ci.yml', 'scripts/merge-gate.mjs', 'backend/main.go'] }))
  assert.deepEqual([r.readCarefully, r.deploys], [['.github/workflows/ci.yml', 'scripts/merge-gate.mjs'], true])
})
