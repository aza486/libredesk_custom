import assert from 'node:assert/strict'
import test from 'node:test'
import { validateVitest, validateCypress } from './frontend-reports.mjs'

const root = '/synthetic-ci'
const vitestFiles = ['frontend/a.test.js', 'frontend/b.test.js']
const cypressFiles = ['frontend/cypress/e2e/a.cy.js', 'frontend/cypress/e2e/b.cy.js']
const known = [{ file: cypressFiles[1], title: 'SYNTHETIC known pending' }]
const viReport = () => ({
  success: true,
  numFailedTests: 0,
  numPendingTests: 0,
  numTodoTests: 0,
  numTotalTests: 2,
  numPassedTests: 2,
  testResults: vitestFiles.map((file) => ({
    name: `${root}/${file}`,
    status: 'passed',
    assertionResults: [{ status: 'passed', fullName: 'SYNTHETIC test' }]
  }))
})
const cyReport = () => ({
  totalFailed: 0,
  totalTests: 3,
  totalPassed: 2,
  totalPending: 1,
  totalSkipped: 0,
  runs: cypressFiles.map((file, i) => ({
    spec: { absolute: `${root}/${file}` },
    stats: { failures: 0 },
    tests: [
      { title: ['SYNTHETIC suite', 'success'], state: 'passed' },
      ...(i ? [{ title: ['SYNTHETIC suite', known[0].title], state: 'pending' }] : [])
    ]
  }))
})

test('Vitest accepts complete success and emits metadata only', () => {
  const report = viReport()
  report.testResults[0].failureMessages = ['SYNTHETIC PRIVATE MARKER']
  const result = validateVitest(report, vitestFiles, root, 2)
  assert.equal(result.lines.length, 2)
  assert(!JSON.stringify(result).includes('PRIVATE MARKER'))
})
for (const [label, change] of [
  [
    'failed tests',
    (r) => {
      r.success = false
      r.numFailedTests = 1
    }
  ],
  [
    'pending',
    (r) => {
      r.numPendingTests = 1
    }
  ],
  [
    'todo',
    (r) => {
      r.numTodoTests = 1
    }
  ],
  [
    'missing file',
    (r) => {
      r.testResults.pop()
    }
  ],
  [
    'duplicate file',
    (r) => {
      r.testResults[1] = r.testResults[0]
    }
  ],
  [
    'incomplete assertions',
    (r) => {
      r.testResults[0].assertionResults[0].status = 'pending'
    }
  ],
  [
    'count mismatch',
    (r) => {
      r.numPassedTests = 1
    }
  ]
]) {
  test(`Vitest rejects ${label}`, () => {
    const report = viReport()
    change(report)
    assert.throws(() => validateVitest(report, vitestFiles, root, 2))
  })
}
test('Vitest enforces reviewed minimum independently of internally consistent totals', () => {
  assert.throws(() => validateVitest(viReport(), vitestFiles, root, 1205))
})
test('Cypress accepts every spec and exact known pending', () => {
  const result = validateCypress(cyReport(), cypressFiles, known, root, 'e2e')
  assert(result.title.includes('2 passed / 1 known pending'))
})
for (const [label, change] of [
  [
    'startup failure',
    (r) => {
      r.failures = 1
    }
  ],
  [
    'failed tests',
    (r) => {
      r.totalFailed = 1
    }
  ],
  [
    'missing spec',
    (r) => {
      r.runs.pop()
    }
  ],
  [
    'duplicate spec',
    (r) => {
      r.runs[1] = r.runs[0]
    }
  ],
  [
    'empty spec',
    (r) => {
      r.runs[0].tests = []
    }
  ],
  [
    'unreviewed pending',
    (r) => {
      r.runs[1].tests[1].title = ['SYNTHETIC unknown']
    }
  ],
  [
    'hook-skipped test',
    (r) => {
      r.runs[1].tests[1].state = 'skipped'
    }
  ],
  [
    'count mismatch',
    (r) => {
      r.totalPassed = 1
    }
  ],
  [
    'duplicate known pending',
    (r) => {
      r.runs[1].tests.push(r.runs[1].tests[1])
    }
  ]
]) {
  test(`Cypress rejects ${label}`, () => {
    const report = cyReport()
    change(report)
    assert.throws(() => validateCypress(report, cypressFiles, known, root, 'e2e'))
  })
}

test('Cypress rejects an internally consistent reduction below reviewed count', () => {
  assert.throws(() => validateCypress(cyReport(), cypressFiles, known, root, 'e2e', 625))
})
test('Cypress rejects disappearance of a documented pending identity', () => {
  const r = cyReport()
  r.runs[1].tests[1].state = 'passed'
  r.totalPassed++
  r.totalPending--
  assert.throws(() => validateCypress(r, cypressFiles, known, root, 'e2e'))
})
test('Cypress rejects missing reports', () => {
  assert.throws(() => validateCypress(null, cypressFiles, known, root, 'e2e'))
})

test('reviewed identities prevent replacement with equal aggregate count; new tests remain allowed', () => {
  const required = { [vitestFiles[0]]: ['SYNTHETIC removed test'] }
  assert.throws(() => validateVitest(viReport(), vitestFiles, root, 2, required))
  const accepted = validateVitest(viReport(), vitestFiles, root, 2, {
    [vitestFiles[0]]: ['SYNTHETIC test']
  })
  assert.equal(accepted.identities[vitestFiles[0]].length, 1)
  assert.throws(() =>
    validateCypress(cyReport(), cypressFiles, known, root, 'e2e', 3, {
      [cypressFiles[0]]: ['SYNTHETIC removed test']
    })
  )
})
test('missing identities and missing repeated occurrences are rejected', () => {
  const report = viReport()
  delete report.testResults[0].assertionResults[0].fullName
  assert.throws(() => validateVitest(report, vitestFiles, root, 2))
  assert.throws(() =>
    validateVitest(viReport(), vitestFiles, root, 2, {
      [vitestFiles[0]]: ['SYNTHETIC test', 'SYNTHETIC test']
    })
  )
})
