import assert from 'node:assert/strict'
import test from 'node:test'
import { previousTags, shipped, update } from './milestone.mjs'

test('only earlier published stable releases exclude commits on a retry', () => {
  const releases = ['v1.0.0', 'v1.0.1', 'v1.0.2', 'v1.1.0-rc.1', 'v1.1.0', 'v1.2.0']
    .map((tag_name, index) => ({ tag_name, published_at: String(index) }))
  releases[1].draft = true
  releases[2].prerelease = true
  assert.deepEqual(previousTags(releases, 'v1.1.0'), ['v1.0.0'])
  for (const tag of ['v1.0.1', 'v1.0.2', 'v1.1.0-rc.1', 'v2.0.0']) {
    assert.equal(previousTags(releases, tag), null)
  }
})

test('only merged changes in the range and issues last closed by them', () => {
  const pulls = ['old', 'new', 'later'].map((id) => ({ id, mergeCommit: { oid: id } }))
  const issue = (id, stateReason = 'COMPLETED') => ({
    stateReason, timelineItems: { nodes: [{ closer: id ? { id } : null }] },
  })
  const issues = [issue('new'), issue('old'), issue(null), issue('new', 'NOT_PLANNED')]
  assert.deepEqual(shipped(new Set(['new']), pulls, issues), [pulls[1], issues[0]])
})

test('create, assign and close, then retry without writes', () => {
  const milestone = { number: 7, title: '1.0.0', open_issues: 0, state: 'open' }
  const writes = []
  function request(path, ...args) {
    if (args.length) writes.push([path.split('/').at(-1), args.at(-1)])
    return milestone
  }
  const item = { number: 42 }
  update('1.0.0', 'url', [], [item], true, request)
  assert.deepEqual(writes, [['milestones', 'description=Release notes: url'],
    ['42', 'milestone=7'], ['7', 'state=closed']])
  milestone.state = 'closed'
  update('1.0.0', 'url', [milestone], [{ ...item, milestone }], true, request)
  assert.equal(writes.length, 3)
})

test('preserve other milestones, pending work and dry runs', () => {
  const milestone = { title: '1.0.0', number: 7, open_issues: 1, state: 'open' }
  const read = (_, ...args) => {
    assert.equal(args.length, 0)
    return milestone
  }
  update('1.0.0', 'url', [milestone], [{ number: 2, milestone: { title: '2.0.0' } }], true, read)
  update('1.0.0', 'url', [], [{ number: 2 }], false, read)
})
