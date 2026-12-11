import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import path from 'node:path'
import { baseline, root, filesFor, requireHostedCI, checkSourcePolicy, summary } from './frontend-contracts.mjs'

requireHostedCI()
checkSourcePolicy()
const kind = process.argv[2]
assert(['component', 'e2e'].includes(kind), 'Expected component or e2e')
if (kind === 'e2e') {
  assert(process.env.CYPRESS_BASE_URL === 'http://localhost:9000', 'Refusing a non-isolated application')
  assert(process.env.CYPRESS_MAILHOG_URL === 'http://localhost:8025', 'Refusing a non-isolated mail sink')
  assert(process.env.CYPRESS_SMTP_HOST === 'mailhog' && process.env.CYPRESS_SMTP_PORT === '1025', 'SMTP must remain inside the isolated network')
}
const require = createRequire(path.join(root, 'frontend/package.json'))
const cypress = require('cypress')
const expected = new Set(filesFor(kind))
const result = await cypress.run({
  project: path.join(root, 'frontend'), testingType: kind,
  spec: [...expected].map((file) => path.join(root, file)),
  browser: 'electron', headless: true,
  config: {
    video: false, screenshotOnRunFailure: false,
    supportFile: path.join(root, `frontend/cypress/support/ci-${kind}.js`)
  }
})
assert(!result.failures && Array.isArray(result.runs) && result.totalFailed === 0, 'Cypress failed or did not run')
let passed = 0
let pending = 0
const seen = new Set()
const lines = []
const allowedPending = baseline.cypressPending.map((entry) => `${entry.file}\0${entry.title}`)
for (const run of result.runs) {
  const file = path.relative(root, run.spec.absolute).split(path.sep).join('/')
  assert(expected.has(file) && !seen.has(file) && !run.error, 'Missing/duplicate/failed Cypress spec')
  assert(run.tests.length > 0, `Empty Cypress spec: ${file}`)
  seen.add(file)
  for (const test of run.tests) {
    if (test.state === 'passed') passed++
    else {
      const index = allowedPending.indexOf(`${file}\0${test.title.at(-1)}`)
      assert(test.state === 'pending' && index >= 0, `Unexpected unexecuted Cypress test in ${file}`)
      allowedPending.splice(index, 1)
      pending++
      lines.push(`Known pending: ${file} / ${test.title.at(-1)}`)
    }
  }
  lines.push(`${file}: ${run.tests.length} tests, ${run.stats.failures} failed`)
}
assert(seen.size === expected.size && passed > 0, 'Missing Cypress spec execution')
assert(result.totalTests === passed + pending && result.totalPassed === passed && result.totalPending === pending && result.totalSkipped === 0, 'Cypress counts do not match complete execution')
summary(`Cypress ${kind}: ${seen.size} specs / ${passed} passed / ${pending} known pending`, lines)
