import { writeFileSync } from 'node:fs'
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import path from 'node:path'
import {
  baseline,
  root,
  filesFor,
  requireHostedCI,
  checkSourcePolicy,
  summary
} from './frontend-contracts.mjs'
import { validateCypress } from './frontend-reports.mjs'

requireHostedCI()
checkSourcePolicy()
const kind = process.argv[2]
assert(['component', 'e2e'].includes(kind), 'Expected component or e2e')
if (kind === 'e2e') {
  assert(
    process.env.CYPRESS_BASE_URL === 'http://localhost:9000',
    'Refusing a non-isolated application'
  )
  assert(
    process.env.CYPRESS_MAILHOG_URL === 'http://localhost:8025',
    'Refusing a non-isolated mail sink'
  )
  assert(
    process.env.CYPRESS_SMTP_HOST === 'mailhog' && process.env.CYPRESS_SMTP_PORT === '1025',
    'SMTP must remain inside the isolated network'
  )
}
const require = createRequire(path.join(root, 'frontend/package.json'))
const cypress = require('cypress')
const expected = new Set(filesFor(kind))
const result = await cypress.run({
  project: path.join(root, 'frontend'),
  testingType: kind,
  spec: [...expected].map((file) => path.join(root, file)),
  browser: 'electron',
  headless: true,
  config: {
    video: false,
    screenshotOnRunFailure: false,
    supportFile: path.join(root, `frontend/cypress/support/ci-${kind}.js`)
  }
})
const checked = validateCypress(
  result,
  [...expected],
  baseline.cypressPending,
  root,
  kind,
  baseline.cypressMinimumTests[kind],
  baseline.identities?.[kind]
)
summary(checked.title, checked.lines)

if (process.argv[3] === '--identity-candidate') {
  if (!process.argv[4]) throw new Error('Expected candidate output path')
  writeFileSync(process.argv[4], JSON.stringify({ [kind]: checked.identities }, null, 2) + '\n', {
    flag: 'wx',
    mode: 0o600
  })
}
