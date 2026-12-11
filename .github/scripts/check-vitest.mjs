import { readFileSync } from 'node:fs'
import { baseline, filesFor, root, checkSourcePolicy, summary } from './frontend-contracts.mjs'
import { validateVitest } from './frontend-reports.mjs'

checkSourcePolicy()
const report = JSON.parse(readFileSync(process.argv[2], 'utf8'))
const result = validateVitest(report, filesFor('vitest'), root, baseline.vitestMinimumTests)
summary(result.title, result.lines)
