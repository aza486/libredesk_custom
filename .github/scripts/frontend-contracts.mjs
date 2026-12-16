import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { readFileSync, appendFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

export const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
export const baseline = JSON.parse(
  readFileSync(path.join(root, '.github/ci/frontend-baseline.json'), 'utf8')
)
export const tracked = () =>
  execFileSync('git', ['ls-files', '-z', 'frontend'], {
    cwd: root,
    encoding: 'utf8'
  })
    .split('\0')
    .filter(Boolean)

export function filesFor(kind) {
  const files = tracked().filter((file) => {
    if (kind === 'vitest')
      return /\.(?:test|spec)\.[cm]?[jt]sx?$/.test(file) && !file.includes('/cypress/')
    if (kind === 'e2e')
      return file.startsWith('frontend/cypress/e2e/') && /\.(?:cy|spec)\.[jt]sx?$/.test(file)
    return (
      /\/__tests__\/[^/]+\.(?:cy|spec)\.[jt]sx?$/.test(file) &&
      /frontend\/(?:src|apps\/main\/src)\//.test(file)
    )
  })
  for (const required of baseline.files[kind])
    assert(files.includes(required), `Missing baseline ${kind} file: ${required}`)
  assert(files.length >= baseline.minimumFiles[kind], `Reduced ${kind} file inventory`)
  return files
}

export function checkSourcePolicy() {
  for (const kind of ['vitest', 'component', 'e2e']) {
    for (const file of filesFor(kind)) {
      const source = readFileSync(path.join(root, file), 'utf8')
      assert(
        !/\b(?:it|test|describe|suite)\s*\.\s*(?:only|skipIf|runIf|todo)\b|\bthis\s*\.\s*skip\s*\(/.test(
          source
        ),
        `Focused/conditional/todo test in ${file}`
      )
      const markers = [...source.matchAll(/\b(it|test|describe|suite)\s*\.\s*skip\s*\(/g)]
      const allowed = baseline.cypressPending.filter((entry) => entry.file === file)
      const remaining = allowed.map((entry) => `'${entry.title}'`)
      const titles = [...source.matchAll(/\bit\.skip\(\s*('(?:\\.|[^'\\])*')/g)].map(
        (match) => match[1]
      )
      assert(allowed.length === titles.length, `Missing documented pending in ${file}`)
      assert(markers.length === titles.length, `Unreviewed skip form in ${file}`)
      for (const title of titles) {
        // Existing baseline titles contain no escapes; unknown escaped forms fail closed.
        const index = remaining.indexOf(title)
        assert(!title.includes('\\') && index >= 0, `Unreviewed skip in ${file}`)
        remaining.splice(index, 1)
      }
    }
  }
}

export function summary(title, lines) {
  console.log(title)
  for (const line of lines) console.log(line)
  if (process.env.GITHUB_ACTIONS === 'true' && process.env.GITHUB_STEP_SUMMARY) {
    appendFileSync(process.env.GITHUB_STEP_SUMMARY, `## ${title}\n\n${lines.join('\n\n')}\n`)
  }
}

export function requireHostedCI() {
  assert(
    process.env.GITHUB_ACTIONS === 'true' &&
      process.env.RUNNER_ENVIRONMENT === 'github-hosted' &&
      process.env.RUNNER_OS === 'Linux' &&
      process.env.RUNNER_ARCH === 'X64',
    'Requires GitHub-hosted Linux AMD64'
  )
}
