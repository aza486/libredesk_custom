import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { filesFor, root, checkSourcePolicy, summary } from './frontend-contracts.mjs'

checkSourcePolicy()
const report = JSON.parse(readFileSync(process.argv[2], 'utf8'))
assert(report.success === true && report.numFailedTests === 0, 'Vitest did not succeed')
assert(report.numPendingTests === 0 && report.numTodoTests === 0, 'Vitest skip/todo is not permitted')
const expected = new Set(filesFor('vitest'))
const seen = new Set()
let assertions = 0
const lines = []
for (const result of report.testResults) {
  const file = path.relative(root, path.resolve(result.name)).split(path.sep).join('/')
  assert(expected.has(file) && !seen.has(file), 'Unexpected or duplicate Vitest file')
  assert(result.status === 'passed' && result.assertionResults.length > 0, `No successful tests in ${file}`)
  assert(result.assertionResults.every((test) => test.status === 'passed'), `Incomplete tests in ${file}`)
  seen.add(file)
  assertions += result.assertionResults.length
  lines.push(`${file}: ${result.assertionResults.length} passed`)
}
assert(seen.size === expected.size, 'Missing Vitest test files')
assert(assertions > 0 && assertions === report.numTotalTests && assertions === report.numPassedTests, 'Vitest count mismatch')
summary(`Vitest: ${seen.size} files / ${assertions} passed / zero skips`, lines)
