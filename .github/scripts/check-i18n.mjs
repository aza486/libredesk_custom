import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { readFileSync, readdirSync } from 'node:fs'
import { createRequire } from 'node:module'
import path from 'node:path'
import { baseline, root, summary } from './frontend-contracts.mjs'

const require = createRequire(path.join(root, 'frontend/package.json'))
// Resolve the compiler used by the installed vue-i18n, matching the existing tests.
const { baseCompile } = createRequire(require.resolve('vue-i18n'))('@intlify/message-compiler')
assert(/^[a-f0-9]{40}$/.test(baseline.baselineCommit), 'Invalid reviewed catalog baseline')

function catalog(raw) {
  const parsed = JSON.parse(raw)
  assert(parsed && !Array.isArray(parsed) && typeof parsed === 'object', 'Expected flat catalog object')
  assert(Object.values(parsed).every((value) => typeof value === 'string'), 'Catalog values must be strings')
  // JSON.parse validates syntax. Tokenize the restricted flat string/string object
  // independently so duplicate keys (including escaped equivalents) cannot disappear.
  const tokens = raw.match(/"(?:\\.|[^"\\])*"|[{}:,]/gs)
  const keys = new Set()
  let index = 1
  assert(tokens[0] === '{', 'Expected catalog object')
  while (tokens[index] !== '}') {
    const key = JSON.parse(tokens[index++])
    assert(!keys.has(key), 'Duplicate catalog key')
    keys.add(key)
    assert(tokens[index++] === ':', 'Invalid catalog pair')
    JSON.parse(tokens[index++])
    if (tokens[index] === ',') index++
    else assert(tokens[index] === '}', 'Invalid catalog separator')
  }
  assert(index === tokens.length - 1 && keys.size === Object.keys(parsed).length, 'Invalid catalog token structure')
  return parsed
}

function compile(message) {
  const errors = []
  const ast = baseCompile(message, { onError: (error) => errors.push(error.code) }).ast
  const params = new Set()
  function visit(node) {
    if (!node || typeof node !== 'object') return
    if (node.type === 4) params.add(`named:${node.key}`)
    if (node.type === 5) params.add(`list:${node.index}`)
    for (const value of Object.values(node)) {
      if (Array.isArray(value)) value.forEach(visit)
      else if (value && typeof value === 'object') visit(value)
    }
  }
  visit(ast)
  return { errors, params: [...params].sort(), branches: ast?.body?.cases?.length || 1 }
}

function inspect(catalogs) {
  const findings = new Map()
  const en = catalogs['en-US.json']
  const source = new Map(Object.entries(en).map(([key, value]) => [key, compile(value)]))
  for (const [locale, target] of Object.entries(catalogs)) {
    const add = (key, kind) => {
      const signature = createHash('sha256').update(JSON.stringify([kind, en[key], target[key]])).digest('hex')
      findings.set(`${locale}/${key}/${kind}`, signature)
    }
    for (const key of Object.keys(en)) {
      if (!Object.hasOwn(target, key)) { add(key, 'missing'); continue }
      if (!target[key].trim()) add(key, 'empty')
    }
    for (const [key, value] of Object.entries(target)) {
      const result = compile(value)
      if (result.errors.length) add(key, 'compiler')
      if (!source.has(key)) { add(key, 'orphan'); continue }
      const ref = source.get(key)
      if (result.errors.length || ref.errors.length) continue
      if (JSON.stringify(result.params) !== JSON.stringify(ref.params)) add(key, 'parameters')
      if (result.branches !== ref.branches) add(key, 'plural_branches')
    }
  }
  return findings
}

const locales = readdirSync(path.join(root, 'i18n')).filter((name) => name.endsWith('.json')).sort()
assert.deepEqual(locales, baseline.locales, 'Preserve the exact eleven catalogs')
assert(locales.length === 11 && locales.includes('en-US.json') && locales.includes('de-DE.json'))
const current = Object.fromEntries(locales.map((name) => [name, catalog(readFileSync(path.join(root, 'i18n', name), 'utf8'))]))
const previous = Object.fromEntries(locales.map((name) => [name, catalog(execFileSync('git', ['show', `${baseline.baselineCommit}:i18n/${name}`], { cwd: root, encoding: 'utf8' }))]))
for (const key of Object.keys(previous['en-US.json'])) assert(Object.hasOwn(current['en-US.json'], key), 'Reference key removed without baseline review')
const oldFindings = inspect(previous)
const newFindings = inspect(current)
const regressions = [...newFindings].filter(([key, signature]) => oldFindings.get(key) !== signature)
summary('i18n JSON / compiler / parameters / plurals', [
  `${locales.length} catalogs; ${Object.keys(current['en-US.json']).length} English reference keys.`,
  `${newFindings.size} current findings; ${regressions.length} new or changed findings.`,
  ...regressions.map(([key]) => `Regression: ${key}`)
])
assert(regressions.length === 0, 'New/changed catalog contract violations require correction or explicit baseline review')
