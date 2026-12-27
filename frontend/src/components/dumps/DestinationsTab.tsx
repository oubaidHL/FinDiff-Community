// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CheckCircle2, Cloud, FolderOpen, HardDrive, Pencil, Server, Trash2, XCircle } from 'lucide-react'
import Modal from '@/components/ui/Modal'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import { destinationsApi, type Destination, type DestinationConfig, type DestinationKind } from '@/api/destinations'
import { ApiError } from '@/api/client'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from './ui'

interface Draft {
  id?: string
  name: string
  keep_last: number
  config: DestinationConfig
  secretsSet: Record<string, boolean>
}

const KINDS: DestinationKind[] = ['s3', 'azure', 'sftp', 'folder']
const kindIcon = { s3: Cloud, azure: Cloud, sftp: Server, folder: FolderOpen } as const

const blank = (kind: DestinationKind): Draft => ({ name: '', keep_last: 0, config: { kind, ...(kind === 'sftp' ? { port: 22 } : {}) }, secretsSet: {} })

// Where finished dumps can be copied: a cloud bucket, a NAS (SFTP) or a mounted folder.
export default function DestinationsTab() {
  const { t } = useTranslation()
  const [list, setList] = useState<Destination[] | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [pendingDelete, setPendingDelete] = useState<Destination | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [note, setNote] = useState<string | null>(null)
  const [testResult, setTestResult] = useState<{ ok: boolean; text: string } | null>(null)
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    destinationsApi
      .list()
      .then(setList)
      .catch(() => setError(t('dumps.storage.loadFailed')))
  }, [t])
  useEffect(load, [load])

  const set = (patch: Partial<DestinationConfig>) => draft && setDraft({ ...draft, config: { ...draft.config, ...patch } })

  async function test() {
    if (!draft) return
    setBusy(true)
    setTestResult(null)
    try {
      const r = await destinationsApi.test(draft.config, draft.id)
      setTestResult(r.ok ? { ok: true, text: r.host_key ? t('dumps.storage.testOkPinned', { key: r.host_key }) : t('dumps.storage.testOk') } : { ok: false, text: r.error ?? '' })
    } catch (e) {
      setTestResult({ ok: false, text: e instanceof ApiError ? e.message : t('dumps.storage.testFailed') })
    } finally {
      setBusy(false)
    }
  }

  async function save() {
    if (!draft) return
    setBusy(true)
    setError(null)
    try {
      const input = { name: draft.name.trim(), keep_last: draft.keep_last, config: draft.config }
      const r = draft.id ? await destinationsApi.update(draft.id, input) : await destinationsApi.create(input)
      setNote(r.note || null)
      setDraft(null)
      load()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.storage.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  async function remove(d: Destination) {
    setPendingDelete(null)
    setError(null)
    try {
      await destinationsApi.remove(d.id)
      load()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.storage.saveFailed'))
    }
  }

  const c = draft?.config
  const secretPh = (key: string) => (draft?.secretsSet[key] ? t('dumps.storage.unchanged') : '')
  const text = (label: string, key: keyof DestinationConfig, opts?: { hint?: string; placeholder?: string; type?: string }) => (
    <Field label={label} hint={opts?.hint}>
      {(id) => (
        <input
          id={id}
          type={opts?.type ?? 'text'}
          autoComplete="off"
          placeholder={opts?.placeholder}
          value={(c?.[key] as string | number | undefined) ?? ''}
          onChange={(e) => set({ [key]: key === 'port' ? Number(e.target.value) : e.target.value } as Partial<DestinationConfig>)}
          className={inputClass}
        />
      )}
    </Field>
  )

  return (
    <div role="tabpanel" id="panel-storage" aria-labelledby="tab-storage" className="space-y-4">
      <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
        <p className="max-w-2xl text-sm text-muted-foreground">{t('dumps.storage.intro')}</p>
        <div className="flex flex-wrap gap-2 lg:shrink-0">
          {KINDS.map((k) => {
            const Icon = kindIcon[k]
            return (
              <button key={k} className={`${btnSecondary} inline-flex items-center gap-1`} onClick={() => { setDraft(blank(k)); setTestResult(null); setError(null) }}>
                <Icon size={14} aria-hidden="true" />
                {t(`dumps.storage.add.${k}`)}
              </button>
            )
          })}
        </div>
      </div>
      {note && (
        <p role="status" className="rounded-md bg-diff-update-bg px-3 py-2 text-sm text-diff-update">
          {note}
        </p>
      )}
      <ErrorNote message={draft ? null : error} />

      {list === null ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : list.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border p-8 text-center text-sm text-muted-foreground">
          <HardDrive className="mx-auto mb-2" size={22} aria-hidden="true" />
          {t('dumps.storage.empty')}
        </div>
      ) : (
        <ul className="grid gap-3 md:grid-cols-2">
          {list.map((d) => {
            const Icon = kindIcon[d.kind]
            const where = d.config.bucket ? `${d.config.bucket}${d.config.prefix ? `/${d.config.prefix}` : ''}` : d.config.container ?? d.config.host ?? d.config.path ?? ''
            return (
              <li key={d.id} className="min-w-0 rounded-lg border border-border bg-card p-4">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <p className="flex items-center gap-1.5 font-medium text-foreground">
                      <Icon size={15} aria-hidden="true" />
                      <span className="truncate">{d.name}</span>
                    </p>
                    <p className="mt-0.5 truncate text-xs text-muted-foreground">
                      {t(`dumps.storage.kinds.${d.kind}`)} · {where}
                    </p>
                  </div>
                  <div className="flex shrink-0">
                    <button className="rounded p-1.5 text-muted-foreground hover:bg-muted" aria-label={t('dumps.storage.edit', { name: d.name })} onClick={() => { setDraft({ id: d.id, name: d.name, keep_last: d.keep_last, config: { ...d.config }, secretsSet: d.secrets_set }); setTestResult(null); setError(null) }}>
                      <Pencil size={15} />
                    </button>
                    <button className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-diff-delete" aria-label={t('dumps.storage.delete', { name: d.name })} onClick={() => setPendingDelete(d)}>
                      <Trash2 size={15} />
                    </button>
                  </div>
                </div>
                <p className="mt-3 flex items-center gap-1.5 text-xs">
                  {d.last_status === 'ok' && (
                    <>
                      <CheckCircle2 size={13} className="text-diff-insert" aria-hidden="true" />
                      {t('dumps.storage.lastOk', { when: d.last_at ? new Date(d.last_at).toLocaleString() : '' })}
                    </>
                  )}
                  {d.last_status === 'error' && (
                    <span className="flex items-start gap-1.5 text-diff-delete">
                      <XCircle size={13} className="mt-0.5 shrink-0" aria-hidden="true" />
                      <span className="break-words">{t('dumps.storage.lastError', { error: d.last_error })}</span>
                    </span>
                  )}
                  {d.last_status === '' && <span className="text-muted-foreground">{t('dumps.storage.neverUsed')}</span>}
                </p>
                <p className="mt-1 text-xs text-muted-foreground">{d.keep_last > 0 ? t('dumps.storage.keeps', { count: d.keep_last }) : t('dumps.storage.keepsAll')}</p>
              </li>
            )
          })}
        </ul>
      )}

      <ConfirmDialog
        open={pendingDelete !== null}
        danger
        title={t('dumps.storage.deleteTitle')}
        message={t('dumps.storage.deleteConfirm', { name: pendingDelete?.name ?? '' })}
        confirmLabel={t('common.delete')}
        onConfirm={() => pendingDelete && remove(pendingDelete)}
        onCancel={() => setPendingDelete(null)}
      />

      <Modal
        open={draft !== null}
        onClose={() => setDraft(null)}
        title={draft ? `${draft.id ? t('dumps.storage.editTitle') : t('dumps.storage.newTitle')} · ${t(`dumps.storage.kinds.${draft.config.kind}`)}` : ''}
        width="max-w-2xl"
        footer={
          <>
            <button className={btnSecondary} onClick={test} disabled={busy}>
              {t('dumps.storage.test')}
            </button>
            <button className={btnSecondary} onClick={() => setDraft(null)}>
              {t('common.cancel')}
            </button>
            <button className={btnPrimary} disabled={busy || !draft?.name.trim()} onClick={save}>
              {busy ? t('common.saving') : t('common.save')}
            </button>
          </>
        }
      >
        {draft && c && (
          <div className="space-y-4">
            <p className="rounded-md bg-diff-update-bg px-3 py-2 text-xs text-diff-update">{t('dumps.storage.plainWarning')}</p>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('dumps.storage.name')}>{(id) => <input id={id} value={draft.name} maxLength={80} onChange={(e) => setDraft({ ...draft, name: e.target.value })} className={inputClass} />}</Field>
              <Field label={t('dumps.storage.keepLast')} hint={t('dumps.storage.keepLastHelp')}>
                {(id) => <input id={id} type="number" min={0} max={1000} value={draft.keep_last} onChange={(e) => setDraft({ ...draft, keep_last: Number(e.target.value) })} className={inputClass} />}
              </Field>
            </div>

            {c.kind === 's3' && (
              <div className="grid gap-3 sm:grid-cols-2">
                {text(t('dumps.storage.f.endpoint'), 'endpoint', { placeholder: 'https://<account>.r2.cloudflarestorage.com', hint: t('dumps.storage.f.endpointHelp') })}
                {text(t('dumps.storage.f.region'), 'region', { placeholder: 'eu-west-3', hint: t('dumps.storage.f.regionHelp') })}
                {text(t('dumps.storage.f.bucket'), 'bucket')}
                {text(t('dumps.storage.f.prefix'), 'prefix', { placeholder: 'findiff', hint: t('dumps.storage.f.prefixHelp') })}
                {text(t('dumps.storage.f.accessKey'), 'access_key')}
                <Field label={t('dumps.storage.f.secretKey')}>
                  {(id) => <input id={id} type="password" autoComplete="new-password" placeholder={secretPh('secret_key')} value={c.secret_key ?? ''} onChange={(e) => set({ secret_key: e.target.value })} className={inputClass} />}
                </Field>
                <label className="flex items-center gap-2 text-sm sm:col-span-2">
                  <input type="checkbox" checked={!!c.path_style} onChange={(e) => set({ path_style: e.target.checked })} />
                  {t('dumps.storage.f.pathStyle')}
                </label>
              </div>
            )}

            {c.kind === 'azure' && (
              <div className="grid gap-3 sm:grid-cols-2">
                {text(t('dumps.storage.f.account'), 'account')}
                <Field label={t('dumps.storage.f.accountKey')}>
                  {(id) => <input id={id} type="password" autoComplete="new-password" placeholder={secretPh('account_key')} value={c.account_key ?? ''} onChange={(e) => set({ account_key: e.target.value })} className={inputClass} />}
                </Field>
                {text(t('dumps.storage.f.container'), 'container')}
                {text(t('dumps.storage.f.prefix'), 'prefix', { placeholder: 'findiff', hint: t('dumps.storage.f.prefixHelp') })}
                {text(t('dumps.storage.f.endpointAzure'), 'endpoint', { hint: t('dumps.storage.f.endpointAzureHelp') })}
              </div>
            )}

            {c.kind === 'sftp' && (
              <div className="grid gap-3 sm:grid-cols-2">
                {text(t('dumps.storage.f.host'), 'host', { placeholder: 'nas.company.local' })}
                {text(t('dumps.storage.f.port'), 'port', { type: 'number' })}
                {text(t('dumps.storage.f.user'), 'user')}
                <Field label={t('dumps.storage.f.password')}>
                  {(id) => <input id={id} type="password" autoComplete="new-password" placeholder={secretPh('password')} value={c.password ?? ''} onChange={(e) => set({ password: e.target.value })} className={inputClass} />}
                </Field>
                <div className="sm:col-span-2">
                  <Field label={t('dumps.storage.f.privateKey')} hint={t('dumps.storage.f.privateKeyHelp')}>
                    {(id) => <textarea id={id} rows={3} spellCheck={false} placeholder={secretPh('private_key')} value={c.private_key ?? ''} onChange={(e) => set({ private_key: e.target.value })} className={`${inputClass} font-mono text-xs`} />}
                  </Field>
                </div>
                {text(t('dumps.storage.f.remoteDir'), 'remote_dir', { placeholder: '/backups' })}
                {text(t('dumps.storage.f.prefix'), 'prefix', { placeholder: 'findiff', hint: t('dumps.storage.f.prefixHelp') })}
                <div className="sm:col-span-2">
                  {text(t('dumps.storage.f.hostKey'), 'host_key', { hint: t('dumps.storage.f.hostKeyHelp'), placeholder: 'SHA256:…' })}
                </div>
              </div>
            )}

            {c.kind === 'folder' && (
              <div className="grid gap-3 sm:grid-cols-2">
                <div className="sm:col-span-2">{text(t('dumps.storage.f.path'), 'path', { placeholder: '/mnt/nas/backups', hint: t('dumps.storage.f.pathHelp') })}</div>
                {text(t('dumps.storage.f.prefix'), 'prefix', { placeholder: 'findiff', hint: t('dumps.storage.f.prefixHelp') })}
              </div>
            )}

            {testResult && (
              <p role="status" className={`flex items-start gap-1.5 rounded-md px-3 py-2 text-sm ${testResult.ok ? 'bg-diff-insert-bg text-diff-insert' : 'bg-diff-delete-bg text-diff-delete'}`}>
                {testResult.ok ? <CheckCircle2 size={15} className="mt-0.5 shrink-0" aria-hidden="true" /> : <XCircle size={15} className="mt-0.5 shrink-0" aria-hidden="true" />}
                <span className="break-words">{testResult.text}</span>
              </p>
            )}
            <ErrorNote message={error} />
          </div>
        )}
      </Modal>
    </div>
  )
}
