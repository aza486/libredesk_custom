// Standalone synthetic browser project; never loads the PixelDesk app or E2E suite.
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')

assert(
  process.env.GITHUB_ACTIONS === 'true' &&
    process.env.RUNNER_ENVIRONMENT === 'github-hosted' &&
    process.env.RUNNER_OS === 'Linux' &&
    process.env.RUNNER_ARCH === 'X64',
  'Smoke browser requires a temporary hosted Linux AMD64 runner'
)
const directory = fs.realpathSync(process.argv[2])
const temporary = fs.realpathSync(process.env.RUNNER_TEMP)
assert(
  path.dirname(directory) === temporary &&
    /^pixeldesk-runtime\.[A-Za-z0-9]+$/.test(path.basename(directory)),
  'Only the generated runtime directory may contain the synthetic Cypress project'
)
const project = path.join(directory, 'cypress')
fs.mkdirSync(project)
fs.copyFileSync(path.join(__dirname, 'infra-smoke.cy.js'), path.join(project, 'infra-smoke.cy.js'))
fs.copyFileSync(
  path.resolve('frontend/cypress/support/ci-network.js'),
  path.join(project, 'ci-network.js')
)
const cypress = require(path.resolve('frontend/node_modules/cypress'))
cypress
  .run({
    project,
    configFile: false,
    browser: 'electron',
    headless: true,
    config: {
      e2e: {
        baseUrl: 'http://localhost:9000',
        supportFile: path.join(project, 'ci-network.js'),
        specPattern: 'infra-smoke.cy.js'
      },
      video: false,
      screenshotOnRunFailure: false,
      retries: 0
    }
  })
  .then((result) => {
    assert(
      !result.failures &&
        result.totalTests === 2 &&
        result.totalPassed === 2 &&
        result.totalFailed === 0 &&
        result.totalPending === 0 &&
        result.totalSkipped === 0,
      'Both synthetic Electron transport tests must pass'
    )
  })
  .catch(() => {
    console.error('Synthetic Electron/Cypress transport check failed')
    process.exitCode = 1
  })
