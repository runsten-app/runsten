// check-docs checks the documentation without building it: the sidebar is valid JSON and
// each of its links, and each relative link of a page, leads to a page that exists. The
// anchors are not checked: the site's build does. Node alone, no dependency.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'

const root = 'documentation'
const errors = []

// page resolves a path of the documentation, as the site serves it, to its Markdown file.
const page = (path) =>
  [path, `${path}.md`, join(path, 'index.md')].find((p) => existsSync(p) && statSync(p).isFile())

const walk = (dir) =>
  readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? walk(join(dir, e.name)) : [join(dir, e.name)],
  )

let sidebar = []
try {
  sidebar = JSON.parse(readFileSync(join(root, 'sidebar.json'), 'utf8'))
} catch (e) {
  errors.push(`sidebar.json: ${e.message}`)
}
const links = (items) => items.flatMap((i) => [...(i.link ? [i.link] : []), ...links(i.items ?? [])])
for (const link of links(sidebar)) {
  const path = link.replace(/^\/docs\/?/, '').split('#')[0]
  if (!page(join(root, path))) errors.push(`sidebar.json: ${link} leads to no page`)
}

for (const file of walk(root).filter((f) => f.endsWith('.md'))) {
  const text = readFileSync(file, 'utf8').replace(/```[\s\S]*?```/g, '')
  for (const [, target] of text.matchAll(/\]\(([^)\s]+)\)/g)) {
    if (/^([a-z]+:|#|\/)/.test(target)) continue // outside, in the page, or in the site
    const path = decodeURIComponent(target.split('#')[0])
    if (!page(join(dirname(file), path))) errors.push(`${relative('.', file)}: ${target} leads to no page`)
  }
}

if (errors.length) {
  console.error(errors.join('\n'))
  process.exit(1)
}
console.log('documentation: every link leads to a page')
