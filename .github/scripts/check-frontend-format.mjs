import { execFileSync } from 'node:child_process'
import path from 'node:path'
import { baseline, root } from './frontend-contracts.mjs'

const files = execFileSync('git', ['diff', '--name-only', '-z', '--diff-filter=ACMR', baseline.baselineCommit, 'HEAD', '--', 'frontend'], { cwd: root, encoding: 'utf8' })
  .split('\0').filter((file) => /\.(?:[cm]?[jt]sx?|vue|json|ya?ml|s?css|html)$/.test(file))
for (let index = 0; index < files.length; index += 100) {
  execFileSync('pnpm', ['exec', 'prettier', '--check', ...files.slice(index, index + 100).map((file) => './' + file.slice('frontend/'.length))], { cwd: path.join(root, 'frontend'), stdio: 'inherit' })
}
console.log(`Checked formatting of ${files.length} frontend files changed since the reviewed baseline.`)
