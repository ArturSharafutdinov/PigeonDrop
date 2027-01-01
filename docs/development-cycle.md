# The development cycle

Agents do the work; a person says what to build and answers questions. The person's part is to describe features, read short reports and answer what only they can answer.

| Step | Who | Ends with |
|---|---|---|
| Describe a feature | the person | a few sentences |
| Ask what is unclear, build it, test it, open a pull request | the author (the main session) | a pull request with green CI |
| Run the app on every emulated watch | the tester ([`.claude/agents/tester.md`](../.claude/agents/tester.md)), when the watch app changed | a [device lab](device-lab.md) report |
| Fix what was found | the author | back to the tester |
| Review and merge | the merger ([`.claude/agents/merger.md`](../.claude/agents/merger.md)), never the author | the change in `main`, deployed if the server changed |
| Tell the person | the author | a short report |

## What has to be true for a merge

[`scripts/merge-gate.mjs`](../scripts/merge-gate.mjs) checks the facts: the pull request is open, contains the newest `main`, every CI check is green, and, if the watch app changed, there is a complete and passing device lab report of exactly this code, made from committed files. The merger then reads the change. It merges only the commit that was checked.

## When the person is asked first

Only for what cannot be taken back:

- stored data is deleted or overwritten;
- a protection gets weaker, the rules on this page included;
- it costs money;
- it is published for good, above all a release in the store;
- it comes from a fork.

Before a release in the store the person also tries the build on a real watch: microphone, Bluetooth and the screen going dark are what the lab cannot check.

## The report to the person

At most ten lines: what works now that did not before, what was merged, what was not checked, and the one question, if there is one. Details stay in the pull request and the lab's report.

## Where it runs

On the developer's computer, in Claude Code: the lab needs Windows. It needs `gh auth login` once. All agents act on GitHub as the person who signed in, so GitHub cannot tell the author from the merger; that they are different is a rule of the process and not something GitHub enforces.
