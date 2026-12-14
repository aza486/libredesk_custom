// No Cypress package, browser, Docker or network: execute the real helper with a fake module.
const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const test = require('node:test')
const { createRequire } = require('node:module')
const { runSmoke } = require('./infra-cypress.cjs')

const success = () => ({
  totalTests: 2,
  totalPassed: 2,
  totalFailed: 0,
  totalPending: 0,
  totalSkipped: 0
})

function fixture(t) {
  const temporary = fs.mkdtempSync(path.join(os.tmpdir(), 'pixeldesk-cypress-contract-'))
  t.after(() => fs.rmSync(temporary, { recursive: true, force: true }))
  const directory = path.join(temporary, 'pixeldesk-runtime.SYNTHETIC')
  fs.mkdirSync(directory)
  const environ = {
    GITHUB_ACTIONS: 'true',
    RUNNER_ENVIRONMENT: 'github-hosted',
    RUNNER_OS: 'Linux',
    RUNNER_ARCH: 'X64',
    RUNNER_TEMP: temporary
  }
  return { temporary, directory, environ }
}

test('real generated CJS configuration and actual run options retain every smoke contract', async (t) => {
  const { directory, environ } = fixture(t)
  let calls = 0
  await runSmoke(directory, {
    environ,
    loadCypress: () => ({
      run: async (options) => {
        calls++
        const project = path.join(directory, 'cypress')
        assert.deepEqual(options, {
          project,
          configFile: path.join(project, 'cypress.config.cjs'),
          testingType: 'e2e',
          browser: 'electron',
          headless: true
        })
        const config = createRequire(__filename)(options.configFile)
        assert.deepEqual(config, {
          e2e: {
            baseUrl: 'http://localhost:9000',
            supportFile: path.join(project, 'ci-network.js'),
            specPattern: 'infra-smoke.cy.js'
          },
          video: false,
          screenshotOnRunFailure: false,
          retries: 0
        })
        assert.equal(
          fs.readFileSync(config.e2e.supportFile, 'utf8'),
          fs.readFileSync('frontend/cypress/support/ci-network.js', 'utf8')
        )
        const source = fs.readFileSync(path.join(project, config.e2e.specPattern), 'utf8')
        assert.equal(source, fs.readFileSync(path.join(__dirname, 'infra-smoke.cy.js'), 'utf8'))
        assert.equal([...source.matchAll(/\bit\(/g)].length, 2)
        assert(!/\b(?:it|describe)\.(?:skip|only)/.test(source))
        return success()
      }
    })
  })
  assert.equal(calls, 1)
})

for (const [name, change] of [
  ['startup failure', (result) => (result.failures = 1)],
  ['missing case', (result) => (result.totalTests = 1)],
  ['failed case', (result) => (result.totalFailed = 1)],
  ['incomplete pass count', (result) => (result.totalPassed = 1)],
  ['pending case', (result) => (result.totalPending = 1)],
  ['skipped case', (result) => (result.totalSkipped = 1)]
]) {
  test(`smoke rejects ${name}`, async (t) => {
    const { directory, environ } = fixture(t)
    const result = success()
    change(result)
    await assert.rejects(
      runSmoke(directory, { environ, loadCypress: () => ({ run: async () => result }) }),
      /Both synthetic Electron transport tests must pass/
    )
  })
}

test('local invocation fails before filesystem access or Cypress loading', async () => {
  await assert.rejects(
    runSmoke('/synthetic-path-that-does-not-exist', {
      environ: {},
      loadCypress: () => assert.fail('Cypress must not load before the guard')
    }),
    /temporary hosted Linux AMD64 runner/
  )
})

test('project outside the validated temporary directory is refused', async (t) => {
  const { temporary, environ } = fixture(t)
  await assert.rejects(
    runSmoke(temporary, {
      environ,
      loadCypress: () => assert.fail('Cypress must not load for an invalid path')
    }),
    /Only the generated runtime directory/
  )
  assert(!fs.existsSync(path.join(temporary, 'cypress')))
})
