import { readFileSync, writeFileSync } from 'node:fs'
import { baseline, filesFor, root, checkSourcePolicy, summary } from './frontend-contracts.mjs'
import { validateVitest } from './frontend-reports.mjs'

checkSourcePolicy()
const report = JSON.parse(readFileSync(process.argv[2], 'utf8'))
const result = validateVitest(
  report,
  filesFor('vitest'),
  root,
  baseline.vitestMinimumTests,
  baseline.identities?.vitest
)
summary(result.title, result.lines)

if (process.argv[3] === '--identity-candidate') {
  if (!process.argv[4]) throw new Error('Expected candidate output path')
  writeFileSync(process.argv[4], JSON.stringify({ vitest: result.identities }, null, 2) + '\n', {
    flag: 'wx',
    mode: 0o600
  })
}
