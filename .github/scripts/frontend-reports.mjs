// Pure result validation: no processes, dependency loads, network or filesystem reads.
import assert from 'node:assert/strict'
import path from 'node:path'

export function validateVitest(report, files, root, minimumTests, requiredIdentities = {}) {
  assert(report?.success === true && report.numFailedTests === 0, 'Vitest did not succeed')
  assert(
    report.numPendingTests === 0 && report.numTodoTests === 0,
    'Vitest skip/todo is not permitted'
  )
  const expected = new Set(files)
  const seen = new Set()
  let assertions = 0
  const identities = {}
  const lines = []
  for (const result of report.testResults) {
    const file = path.relative(root, path.resolve(result.name)).split(path.sep).join('/')
    assert(expected.has(file) && !seen.has(file), 'Unexpected or duplicate Vitest file')
    assert(
      result.status === 'passed' && result.assertionResults.length > 0,
      `No successful tests in ${file}`
    )
    assert(
      result.assertionResults.every((test) => test.status === 'passed'),
      `Incomplete tests in ${file}`
    )
    identities[file] = result.assertionResults.map((test) => {
      assert(
        typeof test.fullName === 'string' && test.fullName.length > 0,
        'Missing Vitest test identity'
      )
      return test.fullName
    })
    seen.add(file)
    assertions += result.assertionResults.length
    lines.push(`${file}: ${result.assertionResults.length} passed`)
  }
  assert(seen.size === expected.size && expected.size > 0, 'Missing Vitest test files')
  assert(
    assertions > 0 && assertions === report.numTotalTests && assertions === report.numPassedTests,
    'Vitest count mismatch'
  )
  assert(
    Number.isInteger(minimumTests) && minimumTests > 0 && assertions >= minimumTests,
    'Vitest test count fell below reviewed minimum'
  )
  protectIdentities(identities, requiredIdentities)
  return {
    identities,
    title: `Vitest: ${seen.size} files / ${assertions} passed / zero skips`,
    lines
  }
}

export function validateCypress(
  result,
  files,
  pendingBaseline,
  root,
  kind,
  minimumTests = 1,
  requiredIdentities = {}
) {
  assert(
    result && !result.failures && Array.isArray(result.runs) && result.totalFailed === 0,
    'Cypress failed or did not run'
  )
  const expected = new Set(files)
  const seen = new Set()
  const identities = {}
  const lines = []
  const allowedPending = pendingBaseline
    .filter((entry) => expected.has(entry.file))
    .map((entry) => `${entry.file}\0${entry.title}`)
  let passed = 0
  let pending = 0
  for (const run of result.runs) {
    const file = path.relative(root, run.spec.absolute).split(path.sep).join('/')
    assert(
      expected.has(file) && !seen.has(file) && !run.error,
      'Missing/duplicate/failed Cypress spec'
    )
    assert(run.tests.length > 0, `Empty Cypress spec: ${file}`)
    identities[file] = run.tests.map((test) => {
      assert(
        Array.isArray(test.title) &&
          test.title.length > 0 &&
          test.title.every((part) => typeof part === 'string' && part.length > 0),
        'Missing Cypress test identity'
      )
      return JSON.stringify(test.title)
    })
    seen.add(file)
    for (const test of run.tests) {
      if (test.state === 'passed') passed++
      else {
        const index = allowedPending.indexOf(`${file}\0${test.title.at(-1)}`)
        assert(
          test.state === 'pending' && index >= 0,
          `Unexpected unexecuted Cypress test in ${file}`
        )
        allowedPending.splice(index, 1)
        pending++
        lines.push(`Known pending: ${file} / ${test.title.at(-1)}`)
      }
    }
    lines.push(`${file}: ${run.tests.length} tests, ${run.stats.failures} failed`)
  }
  assert(seen.size === expected.size && passed > 0, 'Missing Cypress spec execution')
  assert(allowedPending.length === 0, 'Missing documented pending test')
  assert(
    Number.isInteger(minimumTests) && minimumTests > 0 && passed + pending >= minimumTests,
    'Cypress inventory below reviewed minimum'
  )
  assert(
    result.totalTests === passed + pending &&
      result.totalPassed === passed &&
      result.totalPending === pending &&
      result.totalSkipped === 0,
    'Cypress counts do not match complete execution'
  )
  protectIdentities(identities, requiredIdentities)
  return {
    identities,
    title: `Cypress ${kind}: ${seen.size} specs / ${passed} passed / ${pending} known pending`,
    lines
  }
}

// Import only candidates produced after complete successful validation. Review and
// merge them into the existing manifest separately; collection never approves it.
function protectIdentities(observed, required) {
  for (const [file, names] of Object.entries(required)) {
    assert(
      Array.isArray(names) && names.length > 0 && Array.isArray(observed[file]),
      'Invalid/missing identity baseline file'
    )
    const remaining = [...observed[file]]
    for (const name of names) {
      const index = remaining.indexOf(name)
      assert(index >= 0, `Missing reviewed test identity in ${file}`)
      remaining.splice(index, 1)
    }
  }
}
