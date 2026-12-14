// Every message key the panel's code names must exist.
//
// vue-i18n shows a missing key as the key itself, and neither the linter nor
// the type check sees a key written in a template: a typo ships as
// "routes.netHintChek" on the screen. The Russian bundle is typed against the
// English one, so the two have the same keys; this checks the third side,
// the code, and that a message has the same placeholders in both languages.
//
// A key is found as a string literal 'section.name…' (in single quotes or
// backticks, as the code writes them; a double-quoted "nodes.length" is a
// template expression) whose first part is a section of the bundle. Keys
// built at run time (`routes.intent_${i}`) are not literals and are not
// checked.
//
// Run by `npm run lint`. Needs Node 22.18+ (it loads the .ts bundles as they are).
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

if (!process.features.typescript) {
  console.error('i18n keys: needs Node 22.18 or newer (it loads the .ts message bundles as they are)')
  process.exit(1)
}
const { default: en } = await import('../src/i18n/messages/en.ts')
const { default: ru } = await import('../src/i18n/messages/ru.ts')

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const src = join(root, 'src')

/** Dotted path -> message, and the paths that are groups of messages. */
function flatten(tree, prefix = '', leaves = new Map(), groups = new Set()) {
  for (const [k, v] of Object.entries(tree)) {
    const path = prefix ? `${prefix}.${k}` : k
    if (typeof v === 'string') leaves.set(path, v)
    else {
      groups.add(path)
      flatten(v, path, leaves, groups)
    }
  }
  return { leaves, groups }
}

const E = flatten(en)
const R = flatten(ru)
const sections = new Set(Object.keys(en))
const problems = []

// Names only: a plural message repeats its placeholders once per form, and
// languages differ in how many forms they have.
const placeholders = (s) => [...new Set([...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]))].sort().join(',')
for (const [key, text] of E.leaves) {
  const other = R.leaves.get(key)
  if (other === undefined) problems.push(`ru has no "${key}"`)
  else if (placeholders(text) !== placeholders(other)) {
    problems.push(`"${key}": placeholders differ, en {${placeholders(text)}} / ru {${placeholders(other)}}`)
  }
}
for (const key of R.leaves.keys()) if (!E.leaves.has(key)) problems.push(`en has no "${key}"`)

function files(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) files(path, out)
    else if (/\.(vue|ts)$/.test(name) && !name.endsWith('.d.ts')) out.push(path)
  }
  return out
}

// Generated or holding the messages themselves: nothing to look up there.
const skip = [join(src, 'i18n', 'messages'), join(src, 'api', 'schema.ts'), join(src, 'i18n', 'diffLabelKeys.ts')]
const literal = /(['`])([a-z][A-Za-z0-9]*(?:\.[A-Za-z0-9_]+)+)\1/g

for (const file of files(src)) {
  if (skip.some((s) => file.startsWith(s))) continue
  const lines = readFileSync(file, 'utf8').split('\n')
  lines.forEach((line, i) => {
    for (const m of line.matchAll(literal)) {
      const key = m[2]
      if (!sections.has(key.split('.')[0])) continue
      if (E.leaves.has(key) || E.groups.has(key)) continue
      problems.push(`${relative(root, file)}:${i + 1}: no message "${key}"`)
    }
  })
}

if (problems.length) {
  console.error(`i18n keys: ${problems.length} problem(s)`)
  for (const p of problems) console.error(`  ${p}`)
  process.exit(1)
}
console.log(`i18n keys: ${E.leaves.size} messages, every key named in the code exists`)
