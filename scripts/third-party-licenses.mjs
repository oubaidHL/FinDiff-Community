// SPDX-License-Identifier: AGPL-3.0-only

// Writes THIRD_PARTY_LICENSES: the licence texts of everything that ends up in the FinDiff program
// (Go modules, the Go standard library, and the npm packages in the web interface).
// Needs Go, and `npm ci` done in frontend/. Run it with `make licenses` after changing dependencies.
import { execFileSync } from 'node:child_process'
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const backend = join(root, 'backend')
const frontend = join(root, 'frontend')
const isLicence = (name) => /^(licen[cs]e|copying|notice|patents|ofl)([.\-_].*)?$/i.test(name) && !/\.(go|js|ts)$/i.test(name)
const licenceFiles = (dir) => readdirSync(dir).filter((f) => isLicence(f) && statSync(join(dir, f)).isFile()).map((f) => join(dir, f))

// The licence kind, read from the text. Anything unknown stops the script: a person must look at it.
function kind(text) {
  if (/Mozilla Public License,? Version 2\.0/i.test(text)) return 'MPL-2.0'
  if (/SIL OPEN FONT LICENSE Version 1\.1/i.test(text)) return 'OFL-1.1'
  if (/Apache License\s+Version 2\.0/i.test(text)) return 'Apache-2.0'
  if (/Permission is hereby granted, free of charge|Licensed under the MIT license/i.test(text)) return 'MIT'
  if (/Permission to use, copy, modify, and\/?(or)? distribute this software/i.test(text)) return 'ISC'
  if (/Redistribution and use in source and binary forms/i.test(text)) return /Neither the name|may not be used to endorse|names? of .{0,80}contributors/is.test(text) ? 'BSD-3-Clause' : 'BSD-2-Clause'
  return null
}

const parts = new Map() // "name version" -> { url, files: Set }
const add = (name, url, files) => {
  const p = parts.get(name) ?? { url, files: new Set() }
  files.forEach((f) => p.files.add(f))
  parts.set(name, p)
}

const go = (args, env = {}) => execFileSync('go', args, { cwd: backend, encoding: 'utf8', maxBuffer: 1 << 26, env: { ...process.env, CGO_ENABLED: '0', ...env } })
for (const GOARCH of ['amd64', 'arm64']) {
  const list = go(['list', '-deps', '-f', '{{with .Module}}{{.Path}}\t{{.Version}}\t{{.Dir}}\t{{end}}{{.Dir}}', './cmd/findiff'], { GOOS: 'linux', GOARCH })
  for (const line of list.trim().split('\n')) {
    const [path, version, moduleDir, packageDir] = line.split('\t')
    if (!packageDir || !version) continue // the standard library, or FinDiff itself
    const files = []
    for (let dir = packageDir; ; dir = dirname(dir)) {
      files.push(...licenceFiles(dir))
      if (dir === moduleDir) break
    }
    add(`${path} ${version}`, `https://pkg.go.dev/${path}@${version}`, files)
  }
}
const goroot = go(['env', 'GOROOT']).trim()
const goLicence = [goroot, dirname(goroot)].flatMap((d) => (existsSync(join(d, 'LICENSE')) ? [join(d, 'LICENSE')] : [])).slice(0, 1)
add('Go standard library and runtime', 'https://go.dev', goLicence)

const lock = JSON.parse(readFileSync(join(frontend, 'package-lock.json'), 'utf8')).packages
for (const [path, p] of Object.entries(lock)) {
  // Tailwind is a build tool, but its base styles are part of the built CSS.
  if (!path || ((p.dev || p.devOptional) && path !== 'node_modules/tailwindcss')) continue
  const name = path.replace(/^.*node_modules\//, '')
  const dir = join(frontend, path)
  if (!existsSync(dir) && p.optional) continue
  add(`${name} ${p.version}`, `https://www.npmjs.com/package/${name}/v/${p.version}`, licenceFiles(dir))
}

const texts = new Map() // text -> [names]
const rows = []
const problems = []
for (const [name, p] of [...parts].sort(([a], [b]) => (a < b ? -1 : 1))) {
  const contents = [...p.files].sort().map((f) => readFileSync(f, 'utf8').replace(/\r\n/g, '\n').replace(/[ \t]+$/gm, '').trim())
  const kinds = [...new Set(contents.map(kind).filter(Boolean))].sort()
  if (!kinds.length) problems.push(name)
  rows.push(`${name}\n    ${kinds.join(', ')}  ${p.url}`)
  for (const c of new Set(contents)) texts.set(c, [...(texts.get(c) ?? []), name])
}
if (problems.length) {
  console.error(`No known licence text found for:\n  ${problems.join('\n  ')}`)
  process.exit(1)
}

const line = '='.repeat(80)
const out = `THIRD-PARTY LICENCES

FinDiff is licensed under AGPL-3.0-only (see LICENSE). It contains the third-party
parts listed here. Each part keeps its own licence. The address next to a part leads
to its source code.

The Docker image also contains Alpine Linux packages, among them busybox
(GPL-2.0-only), apk-tools (GPL-2.0-only), musl (MIT), su-exec (MIT), OpenSSL
(Apache-2.0) and ca-certificates (MPL-2.0 AND MIT). They are separate programs and are
not changed by FinDiff. Their licences and source code: https://pkgs.alpinelinux.org

This file is made by scripts/third-party-licenses.mjs. Do not edit it by hand.

${line}
PARTS
${line}

${rows.join('\n')}

${[...texts].map(([text, names]) => `${line}\nThis text applies to:\n${names.map((n) => `  ${n}`).join('\n')}\n${line}\n\n${text}\n`).join('\n')}`
writeFileSync(join(root, 'THIRD_PARTY_LICENSES'), out)
console.log(`THIRD_PARTY_LICENSES: ${parts.size} parts, ${texts.size} different texts`)
