import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { root } from './frontend-contracts.mjs'

const node = readFileSync(path.join(root, '.node-version'), 'utf8').trim()
const pkg = JSON.parse(readFileSync(path.join(root, 'frontend/package.json'), 'utf8'))
const version = /^pnpm@(\d+\.\d+\.\d+)$/.exec(pkg.packageManager)?.[1]
assert(version && /^\d+\.\d+\.\d+$/.test(node), 'Exact project toolchain required')
assert(pkg.engines.pnpm === version && [node, `^${node}`].includes(pkg.engines.node), 'Toolchain manifest mismatch')
assert(process.version === `v${node}`, 'Wrong Node version')
assert(execFileSync('pnpm', ['--version'], { cwd: path.join(root, 'frontend'), encoding: 'utf8' }).trim() === version, 'Wrong pnpm version')
console.log(`Node ${node}, pnpm ${version}; frozen installation must verify the two-document project lockfile.`)
