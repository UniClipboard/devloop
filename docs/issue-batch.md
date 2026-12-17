# Batch issue creation

## Failure cases

- Reject invalid reports, missing or duplicate keys, unknown references, repeated
  dependencies, implicit sibling order and cycles before any GitHub calls.
- Keep incomplete batches out of intake. A lost write response requires manual
  inspection. Never retry creation automatically.
- A child must not start on labels, PR merge, manual closure or cancellation of
  its prerequisite. Wait for confirmed App completion and GitHub closure.
- Reject direct enrollment that drops declared dependencies. Recheck the
  recorded graph before acquisition, merge and release.

## Contract

Preview the [example](../examples/issue-batch.json) offline.

```sh
devloop issue create examples/issue-batch.json --dry-run
```

Each entry in `issues` has a unique case-sensitive `key` (ASCII letters,
digits, hyphens and underscores, starting with a letter or digit), an optional
`parent` key, a required `dependencies` array of keys and a standard single
report under `issue`. References stay within the batch. Forward references
work. Use `[]` to allow parallel work. Array order never implies a dependency.
Parents are integration tasks. Each parent automatically depends on all
direct children. In the example, `format` must finish before `cli`, then
`guide` can start. The preview includes inferred dependencies.

Only an authorized operator should submit a batch. Run
`devloop --repo OWNER/NAME issue create FILE` with the matching CLI,
dispatcher and App workflow installed. The command creates reports in
dependency order, writes GitHub sub-issue and blocked-by links using issue
IDs, then adds the dispatch label. The first line of each body records
prerequisite issue numbers. Keep this declaration intact. The result maps
keys to issue numbers and URLs. A successful submission confirms neither a
session start nor completion.

GitHub writes are separate operations. On failure, inspect the reported
key, known numbers and GitHub state. Repair missing links before applying
any remaining dispatch labels. A failed label step may leave earlier issues
eligible. Never resubmit the whole file blindly.

## Admission

Before enrollment, `scan` combines body declarations with GitHub blockers
reported by the issue dependency summary. Only same-repository issues are
supported. Incomplete reads produce diagnostics. The dispatcher keeps
unoffered work pending without reserving a session. After prerequisites
finish, copy the offer's numeric `dependencies` into the App `create`
request. Use individual transitions for dependent work. The L1 transition
batch does not support dependencies.

The App checks the declaration again on enrollment. From that point the
recorded App dependencies govern the workflow. Editing GitHub links does
not rewrite history. Each prerequisite and its transitive dependencies
must have completed App history, a closed GitHub issue and no holds.

## Offline acceptance

Run `python3 e2e/cli.py`, `python3 e2e/run.py` and `python3 e2e/gates.py`.
Inspect the printed JSON receipts. Check the link payloads and partial
failure scenario, the pending dispatch entry for issue 40 while other work
starts, and the writer rejection and successful scan after completion.
Hosted GitHub writes and live Lody sessions require a separate operator-selected
sandbox.
