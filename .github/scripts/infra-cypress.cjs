// Standalone synthetic browser project; never loads the PixelDesk app or E2E suite.
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')

function prepareRun(directory, environ = process.env) {
  assert(
    environ.GITHUB_ACTIONS === 'true' &&
      environ.RUNNER_ENVIRONMENT === 'github-hosted' &&
      environ.RUNNER_OS === 'Linux' &&
      environ.RUNNER_ARCH === 'X64',
    'Smoke browser requires a temporary hosted Linux AMD64 runner'
  )
  directory = fs.realpathSync(directory)
  const temporary = fs.realpathSync(environ.RUNNER_TEMP)
  assert(
    path.dirname(directory) === temporary &&
      /^pixeldesk-runtime\.[A-Za-z0-9]+$/.test(path.basename(directory)),
    'Only the generated runtime directory may contain the synthetic Cypress project'
  )
  const project = path.join(directory, 'cypress')
  fs.mkdirSync(project)
  fs.copyFileSync(
    path.join(__dirname, 'infra-smoke.cy.js'),
    path.join(project, 'infra-smoke.cy.js')
  )
  fs.copyFileSync(
    path.resolve('frontend/cypress/support/ci-network.js'),
    path.join(project, 'ci-network.js')
  )
  const configFile = path.join(project, 'cypress.config.cjs')
  const config = {
    e2e: {
      baseUrl: 'http://localhost:9000',
      supportFile: path.join(project, 'ci-network.js'),
      specPattern: 'infra-smoke.cy.js'
    },
    video: false,
    screenshotOnRunFailure: false,
    retries: 0
  }
  fs.writeFileSync(configFile, `module.exports = ${JSON.stringify(config, null, 2)}\n`, {
    flag: 'wx'
  })
  return { project, configFile, testingType: 'e2e', browser: 'electron', headless: true }
}

async function runSmoke(
  directory,
  {
    environ = process.env,
    loadCypress = () => require(path.resolve('frontend/node_modules/cypress'))
  } = {}
) {
  const options = prepareRun(directory, environ)
  const result = await loadCypress().run(options)
  assert(
    !result.failures &&
      result.totalTests === 2 &&
      result.totalPassed === 2 &&
      result.totalFailed === 0 &&
      result.totalPending === 0 &&
      result.totalSkipped === 0,
    'Both synthetic Electron transport tests must pass'
  )
}

module.exports = { prepareRun, runSmoke }

if (require.main === module) {
  runSmoke(process.argv[2]).catch(() => {
    console.error('Synthetic Electron/Cypress transport check failed')
    process.exitCode = 1
  })
}
