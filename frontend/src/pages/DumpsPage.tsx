// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Download, FileDown, HardDriveUpload, FileUp, KeyRound, Play, RefreshCw, ScrollText, Share2, Square, Trash2, Upload } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import { useDatabases } from '@/components/layout/DatabaseSelect'
import { dumpsApi, type DumpJob, type DumpSchedule } from '@/api/dumps'
import type { MonitoredDatabase } from '@/api/databases'
import { ApiError } from '@/api/client'
import { formatBytes, isActive } from '@/lib/dumpUtils'
import { cn } from '@/lib/utils'
import ExportModal from '@/components/dumps/ExportModal'
import ImportModal from '@/components/dumps/ImportModal'
import ShareModal from '@/components/dumps/ShareModal'
import ScheduleModal from '@/components/dumps/ScheduleModal'
import WriteAccessModal from '@/components/dumps/WriteAccessModal'
import JobLogPanel from '@/components/dumps/JobLogPanel'
import RequestsTab from '@/components/dumps/RequestsTab'
import TemplatesTab from '@/components/dumps/TemplatesTab'
import DestinationsTab from '@/components/dumps/DestinationsTab'
import SendModal from '@/components/dumps/SendModal'
import { shareRequestsApi } from '@/api/shareRequests'
import { btnPrimary, btnSecondary, ErrorNote, KindBadge, ProgressBar, StatusChip } from '@/components/dumps/ui'

const isAnonymized = (o: string) => {
  try {
    return !!JSON.parse(o)?.anonymize
  } catch {
    return false
  }
}

type Tab = 'jobs' | 'schedules' | 'templates' | 'storage' | 'access' | 'requests'

const iconBtn = 'inline-flex rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40'

export default function DumpsPage() {
  const { t } = useTranslation()
  const { databases } = useDatabases()
  const [tab, setTab] = useState<Tab>('jobs')
  const [jobs, setJobs] = useState<DumpJob[]>([])
  const [schedules, setSchedules] = useState<DumpSchedule[]>([])
  const [loadError, setLoadError] = useState<string | null>(null)
  const [selectedId, setSelectedId] = useState<string | null>(null)

  const [exportOpen, setExportOpen] = useState(false)
  const [importOpen, setImportOpen] = useState(false)
  const [importSource, setImportSource] = useState<string | undefined>()
  const [shareJob, setShareJob] = useState<DumpJob | null>(null)
  const [sendJob, setSendJob] = useState<DumpJob | null>(null)
  const [scheduleOpen, setScheduleOpen] = useState(false)
  const [accessDb, setAccessDb] = useState<MonitoredDatabase | null>(null)
  const [deleteJob, setDeleteJob] = useState<DumpJob | null>(null)
  const [deleteSchedule, setDeleteSchedule] = useState<DumpSchedule | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [pendingRequests, setPendingRequests] = useState(0)
  const logRef = useRef<HTMLDivElement>(null)

  const refresh = useCallback(() => {
    dumpsApi
      .listJobs({ limit: 200 })
      .then((j) => {
        setJobs(j)
        setLoadError(null)
      })
      .catch((e) => setLoadError(e instanceof ApiError ? e.message : t('dumps.loadFailed')))
    dumpsApi.listSchedules().then(setSchedules).catch(() => undefined)
    shareRequestsApi.list('pending').then((l) => setPendingRequests(l.length)).catch(() => undefined)
  }, [t])

  useEffect(() => {
    refresh()
  }, [refresh])

  // Poll only while something is in flight (the log panel is live on its own).
  const anyActive = jobs.some((j) => isActive(j.status)) || schedules.some((s) => s.last_status === 'RUNNING')
  useEffect(() => {
    if (!anyActive) return
    const id = window.setInterval(refresh, 3000)
    return () => window.clearInterval(id)
  }, [anyActive, refresh])

  const selected = jobs.find((j) => j.id === selectedId) ?? null
  const dbName = useMemo(() => new Map(databases.map((d) => [d.id, d.name])), [databases])

  function followJob(jobId: string) {
    setSelectedId(jobId)
    setTab('jobs')
    refresh()
    // Bring the live log into view; it is the point of starting a job.
    window.setTimeout(() => logRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' }), 150)
  }

  async function cancel(job: DumpJob) {
    setActionError(null)
    try {
      await dumpsApi.cancel(job.id)
      refresh()
    } catch (e) {
      setActionError(e instanceof ApiError ? e.message : t('dumps.actionFailed'))
    }
  }

  async function confirmDelete() {
    if (!deleteJob) return
    try {
      await dumpsApi.remove(deleteJob.id)
      if (selectedId === deleteJob.id) setSelectedId(null)
      setDeleteJob(null)
      refresh()
    } catch (e) {
      setActionError(e instanceof ApiError ? e.message : t('dumps.actionFailed'))
      setDeleteJob(null)
    }
  }

  async function runSchedule(s: DumpSchedule) {
    setActionError(null)
    try {
      const { job_id } = await dumpsApi.runSchedule(s.id)
      followJob(job_id)
    } catch (e) {
      setActionError(e instanceof ApiError ? e.message : t('dumps.actionFailed'))
    }
  }

  async function toggleSchedule(s: DumpSchedule) {
    setActionError(null)
    try {
      let options: Record<string, unknown> = {}
      try {
        options = JSON.parse(s.options_json)
      } catch {
        // an unreadable stored option block is replaced by defaults on save
      }
      await dumpsApi.updateSchedule(s.id, { name: s.name, options, interval_minutes: s.interval_minutes, keep_last: s.keep_last, enabled: !s.enabled })
      refresh()
    } catch (e) {
      setActionError(e instanceof ApiError ? e.message : t('dumps.actionFailed'))
    }
  }

  async function confirmDeleteSchedule() {
    if (!deleteSchedule) return
    setActionError(null)
    await dumpsApi.deleteSchedule(deleteSchedule.id).catch((e) => setActionError(e instanceof ApiError ? e.message : t('dumps.actionFailed')))
    setDeleteSchedule(null)
    refresh()
  }

  const tabs: { id: Tab; label: string }[] = [
    { id: 'jobs', label: t('dumps.tabs.jobs') },
    { id: 'schedules', label: t('dumps.tabs.schedules') },
    { id: 'templates', label: t('dumps.tabs.templates') },
    { id: 'storage', label: t('dumps.tabs.storage') },
    { id: 'access', label: t('dumps.tabs.access') },
    { id: 'requests', label: pendingRequests > 0 ? `${t('dumps.tabs.requests')} (${pendingRequests})` : t('dumps.tabs.requests') },
  ]

  return (
    <div>
      <PageHeader
        title={t('dumps.title')}
        description={t('dumps.description')}
        actions={
          <div className="flex items-center gap-2">
            <button onClick={() => setExportOpen(true)} className={btnPrimary}>
              <span className="inline-flex items-center gap-1.5">
                <FileDown size={14} aria-hidden="true" />
                {t('dumps.export.button')}
              </span>
            </button>
            <button
              onClick={() => {
                setImportSource(undefined)
                setImportOpen(true)
              }}
              className={btnSecondary}
            >
              <span className="inline-flex items-center gap-1.5">
                <FileUp size={14} aria-hidden="true" />
                {t('dumps.import.button')}
              </span>
            </button>
          </div>
        }
      />

      <div className="space-y-4 px-4 py-4 md:px-8 md:py-6">
        <div className="flex items-center border-b border-border">
          <div role="tablist" aria-label={t('dumps.title')} className="flex min-w-0 flex-1 gap-1 overflow-x-auto">
          {tabs.map((x) => (
            <button
              key={x.id}
              role="tab"
              id={`tab-${x.id}`}
              aria-selected={tab === x.id}
              aria-controls={`panel-${x.id}`}
              onClick={() => setTab(x.id)}
              className={cn('shrink-0 whitespace-nowrap border-b-2 px-3 py-2 text-sm font-medium', tab === x.id ? 'border-primary text-primary' : 'border-transparent text-muted-foreground hover:text-foreground')}
            >
              {x.label}
            </button>
          ))}
          </div>
          <button onClick={refresh} aria-label={t('common.refresh')} className={iconBtn}>
            <RefreshCw size={14} />
          </button>
        </div>

        <ErrorNote message={loadError ?? actionError} />

        {tab === 'jobs' && (
          <div role="tabpanel" id="panel-jobs" aria-labelledby="tab-jobs" className="space-y-4">
            {jobs.length === 0 && !loadError ? (
              <p className="rounded-lg border border-dashed border-border px-4 py-8 text-center text-sm text-muted-foreground">{t('dumps.noJobs')}</p>
            ) : (
              <div className="overflow-x-auto rounded-lg border border-border bg-card">
                <table className="w-full text-sm">
                  <caption className="sr-only">{t('dumps.tabs.jobs')}</caption>
                  <thead>
                    <tr className="border-b border-border text-left text-xs text-muted-foreground">
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.col.type')}</th>
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.database')}</th>
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.col.status')}</th>
                      <th scope="col" className="min-w-40 px-4 py-2 font-medium">{t('dumps.col.progress')}</th>
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.col.created')}</th>
                      <th scope="col" className="px-4 py-2 text-right font-medium">{t('dumps.col.actions')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border">
                    {jobs.map((j) => (
                      <tr key={j.id} className={cn(j.id === selectedId && 'bg-muted/50')}>
                        <td className="px-4 py-2">
                          <KindBadge kind={j.kind} />
                          {isAnonymized(j.options_json) && <span className="ml-1 rounded bg-diff-insert-bg px-1.5 py-0.5 text-xs font-medium text-diff-insert">{t('dumps.anon.badge')}</span>}
                        </td>
                        <td className="px-4 py-2">
                          <span className="font-medium text-foreground">{j.database_name || '—'}</span>
                          {j.engine_type && <span className="ml-1 text-xs text-muted-foreground">{j.engine_type}</span>}
                          {j.schedule_id && <span className="ml-1 text-xs text-muted-foreground">· {t('dumps.scheduled')}</span>}
                        </td>
                        <td className="px-4 py-2">
                          <StatusChip status={j.status} />
                          {j.error && j.status === 'failed' && <p className="mt-1 max-w-xs truncate text-xs text-diff-delete" title={j.error}>{j.error}</p>}
                        </td>
                        <td className="px-4 py-2">
                          <ProgressBar job={j} label={t('dumps.progress')} />
                          <p className="mt-1 text-xs text-muted-foreground">
                            {t('dumps.progressText', { done: j.tables_done, total: j.tables_total, rows: j.rows_done.toLocaleString() })}
                            {j.has_file && ` · ${formatBytes(j.file_bytes)}`}
                          </p>
                        </td>
                        <td className="whitespace-nowrap px-4 py-2 text-xs text-muted-foreground">
                          {new Date(j.created_at).toLocaleString()}
                          <br />
                          {j.created_by}
                        </td>
                        <td className="whitespace-nowrap px-4 py-2 text-right">
                          <button className={iconBtn} aria-label={t('dumps.action.logs')} title={t('dumps.action.logs')} onClick={() => followJob(j.id)}>
                            <ScrollText size={15} />
                          </button>
                          {j.has_file && j.status === 'succeeded' && (
                            <>
                              <a className={iconBtn} aria-label={t('dumps.action.download')} title={t('dumps.action.download')} href={dumpsApi.downloadUrl(j.id)}>
                                <Download size={15} />
                              </a>
                              <button className={iconBtn} aria-label={t('dumps.action.sendTo')} title={t('dumps.action.sendTo')} onClick={() => setSendJob(j)}>
                                <HardDriveUpload size={15} />
                              </button>
                              <button className={iconBtn} aria-label={t('dumps.action.share')} title={t('dumps.action.share')} onClick={() => setShareJob(j)}>
                                <Share2 size={15} />
                              </button>
                              <button
                                className={iconBtn}
                                aria-label={t('dumps.action.importFrom')}
                                title={t('dumps.action.importFrom')}
                                onClick={() => {
                                  setImportSource(j.id)
                                  setImportOpen(true)
                                }}
                              >
                                <Upload size={15} />
                              </button>
                            </>
                          )}
                          {isActive(j.status) ? (
                            <button className={iconBtn} aria-label={t('dumps.action.cancel')} title={t('dumps.action.cancel')} onClick={() => cancel(j)}>
                              <Square size={15} />
                            </button>
                          ) : (
                            <button className={iconBtn} aria-label={t('dumps.action.delete')} title={t('dumps.action.delete')} onClick={() => setDeleteJob(j)}>
                              <Trash2 size={15} />
                            </button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}

            <div ref={logRef}>{selected && <JobLogPanel key={selected.id} job={selected} onClose={() => setSelectedId(null)} onFinished={refresh} />}</div>
          </div>
        )}

        {tab === 'schedules' && (
          <div role="tabpanel" id="panel-schedules" aria-labelledby="tab-schedules" className="space-y-4">
            <div className="flex items-center justify-between gap-3">
              <p className="text-sm text-muted-foreground">{t('dumps.schedules.intro')}</p>
              <button onClick={() => setScheduleOpen(true)} className={btnPrimary}>
                {t('dumps.schedules.new')}
              </button>
            </div>
            {schedules.length === 0 ? (
              <p className="rounded-lg border border-dashed border-border px-4 py-8 text-center text-sm text-muted-foreground">{t('dumps.schedules.none')}</p>
            ) : (
              <div className="overflow-x-auto rounded-lg border border-border bg-card">
                <table className="w-full text-sm">
                  <caption className="sr-only">{t('dumps.tabs.schedules')}</caption>
                  <thead>
                    <tr className="border-b border-border text-left text-xs text-muted-foreground">
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.schedules.name')}</th>
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.col.type')}</th>
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.schedules.flow')}</th>
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.schedules.every')}</th>
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.schedules.nextRun')}</th>
                      <th scope="col" className="px-4 py-2 font-medium">{t('dumps.schedules.lastResult')}</th>
                      <th scope="col" className="px-4 py-2 text-right font-medium">{t('dumps.col.actions')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border">
                    {schedules.map((s) => (
                      <tr key={s.id} className={cn(!s.enabled && 'opacity-60')}>
                        <td className="px-4 py-2 font-medium text-foreground">{s.name}</td>
                        <td className="px-4 py-2"><KindBadge kind={s.kind} /></td>
                        <td className="px-4 py-2 text-xs">
                          {s.kind === 'import' ? `${dbName.get(s.source_database_id) ?? '?'} → ${dbName.get(s.database_id) ?? '?'}` : (dbName.get(s.database_id) ?? '?')}
                        </td>
                        <td className="whitespace-nowrap px-4 py-2 text-xs">{t('dumps.schedules.everyMinutes', { count: s.interval_minutes })}</td>
                        <td className="whitespace-nowrap px-4 py-2 text-xs text-muted-foreground">{s.enabled ? new Date(s.next_run_at).toLocaleString() : t('dumps.schedules.paused')}</td>
                        <td className="max-w-xs truncate px-4 py-2 text-xs" title={s.last_status}>
                          <span className={cn(s.last_status.startsWith('ERROR') ? 'text-diff-delete' : s.last_status === 'OK' ? 'text-diff-insert' : 'text-muted-foreground')}>
                            {s.last_status === 'PENDING' ? t('dumps.schedules.pending') : s.last_status === 'RUNNING' ? t('dumps.status.running') : s.last_status === 'OK' ? t('dumps.status.succeeded') : s.last_status}
                          </span>
                        </td>
                        <td className="whitespace-nowrap px-4 py-2 text-right">
                          <button className={iconBtn} aria-label={t('dumps.schedules.runNow')} title={t('dumps.schedules.runNow')} onClick={() => runSchedule(s)}>
                            <Play size={15} />
                          </button>
                          <button className={cn(iconBtn, 'text-xs font-medium')} onClick={() => toggleSchedule(s)}>
                            {s.enabled ? t('dumps.schedules.pause') : t('dumps.schedules.resume')}
                          </button>
                          <button className={iconBtn} aria-label={t('dumps.action.delete')} title={t('dumps.action.delete')} onClick={() => setDeleteSchedule(s)}>
                            <Trash2 size={15} />
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}

        {tab === 'templates' && <TemplatesTab />}

        {tab === 'storage' && <DestinationsTab />}

        {tab === 'requests' && <RequestsTab onChanged={setPendingRequests} />}

        {tab === 'access' && <WriteAccessTab databases={databases} onConfigure={setAccessDb} refreshKey={accessDb} />}
      </div>

      <ExportModal
        open={exportOpen}
        databases={databases}
        onClose={() => setExportOpen(false)}
        onStarted={(id) => {
          setExportOpen(false)
          followJob(id)
        }}
      />
      <ImportModal
        open={importOpen}
        databases={databases}
        jobs={jobs}
        initialSourceJobId={importSource}
        onClose={() => setImportOpen(false)}
        onStarted={(id) => {
          // An upload only adds a source: keep the dialog open. A real job closes it.
          const job = jobs.find((j) => j.id === id)
          refresh()
          if (!job) {
            dumpsApi.getJob(id).then((j) => {
              if (j.kind === 'upload') return
              setImportOpen(false)
              followJob(id)
            })
          }
        }}
        onNeedWriteAccess={(dbId) => {
          setImportOpen(false)
          setTab('access')
          const d = databases.find((x) => x.id === dbId)
          if (d) setAccessDb(d)
        }}
      />
      <ShareModal job={shareJob} onClose={() => setShareJob(null)} />
      <SendModal
        job={sendJob}
        onClose={() => setSendJob(null)}
        onStarted={(id) => {
          setSendJob(null)
          setTab('jobs')
          refresh()
          followJob(id)
        }}
      />
      <ScheduleModal
        open={scheduleOpen}
        databases={databases}
        onClose={() => setScheduleOpen(false)}
        onSaved={() => {
          setScheduleOpen(false)
          refresh()
        }}
      />
      <WriteAccessTabModal db={accessDb} onClose={() => setAccessDb(null)} />
      <ConfirmDialog
        open={!!deleteJob}
        danger
        title={t('dumps.deleteTitle')}
        message={t('dumps.deleteMessage')}
        confirmLabel={t('common.delete')}
        onConfirm={confirmDelete}
        onCancel={() => setDeleteJob(null)}
      />
      <ConfirmDialog
        open={!!deleteSchedule}
        danger
        title={t('dumps.schedules.deleteTitle')}
        message={t('dumps.schedules.deleteMessage', { name: deleteSchedule?.name ?? '' })}
        confirmLabel={t('common.delete')}
        onConfirm={confirmDeleteSchedule}
        onCancel={() => setDeleteSchedule(null)}
      />
    </div>
  )
}

// ---- write access tab --------------------------------------------------------------

function useAccessStatus(databases: MonitoredDatabase[], refreshKey: unknown) {
  const [status, setStatus] = useState<Record<string, { enabled: boolean; engine_supported: boolean }>>({})
  useEffect(() => {
    let alive = true
    Promise.all(databases.map((d) => dumpsApi.importConnection(d.id).then((s) => [d.id, s] as const).catch(() => [d.id, { enabled: false, engine_supported: false }] as const))).then(
      (pairs) => alive && setStatus(Object.fromEntries(pairs)),
    )
    return () => {
      alive = false
    }
  }, [databases, refreshKey])
  return status
}

function WriteAccessTab({ databases, onConfigure, refreshKey }: { databases: MonitoredDatabase[]; onConfigure: (d: MonitoredDatabase) => void; refreshKey: unknown }) {
  const { t } = useTranslation()
  const status = useAccessStatus(databases, refreshKey)
  return (
    <div role="tabpanel" id="panel-access" aria-labelledby="tab-access" className="space-y-4">
      <p className="max-w-3xl text-sm text-muted-foreground">{t('dumps.access.intro')}</p>
      <div className="overflow-x-auto rounded-lg border border-border bg-card">
        <table className="w-full text-sm">
          <caption className="sr-only">{t('dumps.tabs.access')}</caption>
          <thead>
            <tr className="border-b border-border text-left text-xs text-muted-foreground">
              <th scope="col" className="px-4 py-2 font-medium">{t('dumps.database')}</th>
              <th scope="col" className="px-4 py-2 font-medium">{t('dumps.access.status')}</th>
              <th scope="col" className="px-4 py-2 text-right font-medium">{t('dumps.col.actions')}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {databases.map((d) => {
              const s = status[d.id]
              return (
                <tr key={d.id}>
                  <td className="px-4 py-2">
                    <span className="font-medium text-foreground">{d.name}</span> <span className="text-xs text-muted-foreground">{d.engine_type}</span>
                  </td>
                  <td className="px-4 py-2 text-xs">
                    {!s ? '…' : !s.engine_supported ? t('dumps.access.unsupported') : s.enabled ? <span className="text-diff-insert">{t('dumps.access.enabled')}</span> : <span className="text-muted-foreground">{t('dumps.access.disabled')}</span>}
                  </td>
                  <td className="px-4 py-2 text-right">
                    <button className={btnSecondary} disabled={!s?.engine_supported} onClick={() => onConfigure(d)}>
                      <span className="inline-flex items-center gap-1.5">
                        <KeyRound size={13} aria-hidden="true" />
                        {s?.enabled ? t('dumps.access.change') : t('dumps.access.configure')}
                      </span>
                    </button>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function WriteAccessTabModal({ db, onClose }: { db: MonitoredDatabase | null; onClose: () => void }) {
  const [enabled, setEnabled] = useState(false)
  useEffect(() => {
    setEnabled(false)
    let alive = true
    if (db) dumpsApi.importConnection(db.id).then((s) => alive && setEnabled(s.enabled)).catch(() => undefined)
    return () => {
      alive = false
    }
  }, [db])
  return <WriteAccessModal database={db} enabled={enabled} onClose={onClose} onChanged={onClose} />
}
