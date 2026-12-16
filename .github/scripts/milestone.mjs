// Match the commits shipped for the first time, even when the previous tag was
// a release candidate or its publication failed. No writes without --apply.
import { execFileSync } from 'node:child_process'
import { pathToFileURL } from 'node:url'

const run = (cmd, ...args) =>
  execFileSync(cmd, args, { encoding: 'utf8', maxBuffer: 32 * 1024 * 1024 }).trim()
const api = (...args) => JSON.parse(run('gh', 'api', ...args))
const root = 'repos/{owner}/{repo}'
const list = (path) => api('--paginate', '--slurp', root + path).flat()
const stable = /^v\d+\.\d+\.\d+$/

export function previousTags(releases, tag) {
  const published = releases.filter((r) =>
    stable.test(r.tag_name) && r.published_at && !r.draft && !r.prerelease)
  const current = published.find((r) => r.tag_name === tag)
  if (!current) return null
  return published.filter((r) => r.published_at < current.published_at).map((r) => r.tag_name)
}

function records(field, filter, selection) {
  const query = `query($owner:String!, $repo:String!, $endCursor:String) {
    repository(owner:$owner, name:$repo) {
      ${field}(first:50, after:$endCursor, ${filter}) {
        pageInfo { hasNextPage endCursor }
        nodes { number milestone { title } ${selection} }
      }
    }
  }`
  return api('graphql', '--paginate', '--slurp', '-F', 'owner={owner}', '-F', 'repo={repo}',
    '-f', 'query=' + query).flatMap((page) => page.data.repository[field].nodes)
}

export function shipped(commits, pulls, issues) {
  const merged = pulls.filter((p) => commits.has(p.mergeCommit?.oid))
  const ids = new Set(merged.map((p) => p.id))
  // Only the last closure counts. A mention, a partial fix or a PR in
  // another repository is not evidence that the issue shipped here.
  const resolved = issues.filter((i) =>
    i.stateReason === 'COMPLETED' && ids.has(i.timelineItems.nodes[0]?.closer?.id))
  return [...merged, ...resolved]
}

function reconcile(tag, apply) {
  if (!stable.test(tag)) return
  const releases = list('/releases?per_page=100')
  const previous = previousTags(releases, tag)
  if (!previous) {
    console.log('No published stable release for', tag)
    return
  }
  const ref = (t) => 'refs/tags/' + t
  run('git', 'merge-base', '--is-ancestor', ref(tag), 'origin/main')
  const history = run('git', 'rev-list', ref(tag), '--not', ...previous.map(ref))
  const commits = new Set(history.split('\n').filter(Boolean))
  const pulls = records('pullRequests', 'states:MERGED', 'id mergeCommit { oid }')
  const issues = records('issues', 'states:CLOSED', `stateReason
    timelineItems(itemTypes:[CLOSED_EVENT], last:1) {
      nodes { ... on ClosedEvent { closer { ... on PullRequest { id } } } }
    }`)
  const url = releases.find((r) => r.tag_name === tag).html_url
  const milestones = list('/milestones?state=all&per_page=100')
  const items = shipped(commits, pulls, issues)
  const count = items.filter((item) => item.mergeCommit).length
  console.log(`${tag} includes ${count} pull requests and ${items.length - count} linked issues`)
  update(tag.slice(1), url, milestones, items, apply, api)
}

export function update(title, url, milestones, items, apply, request) {
  let milestone = milestones.find((m) => m.title === title)
  if (!milestone) {
    console.log('Create milestone', title)
    if (apply) milestone = request(root + '/milestones', '-f', 'title=' + title,
      '-f', 'description=Release notes: ' + url)
  }
  for (const item of items) {
    if (item.milestone?.title === title) continue
    if (item.milestone) {
      console.warn(`::warning::#${item.number} already has a different milestone. Review it manually.`)
      continue
    }
    console.log(`Assign #${item.number} to ${title}`)
    if (apply) request(root + '/issues/' + item.number, '-X', 'PATCH', '-F', 'milestone=' + milestone.number)
  }
  if (!milestone) return
  const path = root + '/milestones/' + milestone.number
  const current = request(path)
  if (current.open_issues) {
    console.warn(`::warning::${title} still has ${current.open_issues} open items. Review before closing.`)
  } else if (current.state === 'open') {
    console.log('Close milestone', title)
    if (apply) request(path, '-X', 'PATCH', '-f', 'state=closed')
  }
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  reconcile(process.argv[2], process.argv[3] === '--apply')
}
