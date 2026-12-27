// SPDX-License-Identifier: AGPL-3.0-only

// Builds the Go binary with the built frontend embedded (in a temp copy, so the
// working tree is never touched), seeds a SQLite source database, and runs the
// server in the foreground until Playwright stops it.
import { spawn, execFileSync } from 'node:child_process'
import { cpSync, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const root = resolve(here, '..', '..')
const runDir = resolve(here, '..', '.run')
const PORT = '18080'

function sh(cmd, args, opts = {}) {
  console.log(`$ ${cmd} ${args.join(' ')}`)
  execFileSync(cmd, args, { stdio: 'inherit', ...opts })
}

rmSync(runDir, { recursive: true, force: true })
mkdirSync(runDir, { recursive: true })

// 1. frontend bundle (CI builds it in a prior step; locally build it if missing)
if (!existsSync(join(root, 'frontend', 'dist', 'index.html'))) {
  sh('npm', ['ci'], { cwd: join(root, 'frontend') })
  sh('npm', ['run', 'build'], { cwd: join(root, 'frontend') })
}

// 2. Go binary with the UI embedded, built from a temp copy of the backend
const build = mkdtempSync(join(tmpdir(), 'findiff-e2e-'))
cpSync(join(root, 'backend'), join(build, 'backend'), { recursive: true })
rmSync(join(build, 'backend', 'internal', 'webui', 'dist'), { recursive: true, force: true })
cpSync(join(root, 'frontend', 'dist'), join(build, 'backend', 'internal', 'webui', 'dist'), { recursive: true })
const bin = join(build, 'findiff')
sh('go', ['build', '-o', bin, './cmd/findiff'], { cwd: join(build, 'backend'), env: { ...process.env, CGO_ENABLED: '0' } })

// 3. a SQLite database for FinDiff to monitor
const source = join(runDir, 'source.db')
const sql = [
  'create table accounts(id integer primary key, owner text not null, balance real not null);',
  "insert into accounts values (1,'Alice',100.0),(2,'Bob',250.5),(3,'Carol',75.25);",
].join('\n')
sh('sqlite3', [source, sql])

const dataDir = join(runDir, 'data')
const ctx = { baseURL: `http://127.0.0.1:${PORT}`, source, dataDir, admin: { username: 'admin', password: 'E2e-admin-pass-1' } }
writeFileSync(join(runDir, 'context.json'), JSON.stringify(ctx, null, 2))

// 4. run it
const child = spawn(bin, [], {
  stdio: 'inherit',
  env: {
    ...process.env,
    FINDIFF_PORT: PORT,
    FINDIFF_DATA_DIR: dataDir,
    FINDIFF_MASTER_KEY: Buffer.alloc(32, 7).toString('base64'),
    FINDIFF_ADMIN_USERNAME: ctx.admin.username,
    FINDIFF_ADMIN_PASSWORD: ctx.admin.password,
  },
})
const stop = () => {
  child.kill('SIGTERM')
  rmSync(build, { recursive: true, force: true })
}
process.on('SIGTERM', () => { stop(); process.exit(0) })
process.on('SIGINT', () => { stop(); process.exit(0) })
child.on('exit', (code) => { rmSync(build, { recursive: true, force: true }); process.exit(code ?? 1) })
