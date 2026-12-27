// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { dumpsApi, type DumpJob, type DumpLog, type DumpProgress, type DumpStatus } from '@/api/dumps'
import { appendLog } from '@/lib/dumpUtils'

export interface JobStream {
  logs: DumpLog[]
  progress: DumpProgress | null
  status: DumpStatus | null
  job: DumpJob | null
  connected: boolean
}

const EMPTY: JobStream = { logs: [], progress: null, status: null, job: null, connected: false }

// Follows one job live over Server-Sent Events. The server replays stored log
// lines first and the browser resumes from the last id on reconnect
// (Last-Event-ID), so lines are never lost or doubled. The stream is closed
// explicitly on `done`, otherwise EventSource would reconnect forever.
export function useJobStream(jobId: string | null): JobStream {
  const [state, setState] = useState<JobStream>(EMPTY)

  useEffect(() => {
    setState(EMPTY)
    if (!jobId) return
    const es = new EventSource(dumpsApi.eventsUrl(jobId), { withCredentials: true })

    es.onopen = () => setState((s) => ({ ...s, connected: true }))
    es.onerror = () => setState((s) => ({ ...s, connected: es.readyState === EventSource.OPEN }))

    es.addEventListener('log', (e) => {
      const line = JSON.parse((e as MessageEvent).data) as DumpLog
      setState((s) => {
        const logs = appendLog(s.logs, line)
        return logs === s.logs ? s : { ...s, logs }
      })
    })
    es.addEventListener('job', (e) => {
      const job = JSON.parse((e as MessageEvent).data) as DumpJob
      setState((s) => ({
        ...s,
        job,
        status: job.status,
        progress: { tables_total: job.tables_total, tables_done: job.tables_done, rows_done: job.rows_done, current_table: job.current_table },
      }))
    })
    es.addEventListener('progress', (e) => {
      const progress = JSON.parse((e as MessageEvent).data) as DumpProgress
      setState((s) => ({ ...s, progress }))
    })
    es.addEventListener('status', (e) => {
      const { status } = JSON.parse((e as MessageEvent).data) as { status: DumpStatus }
      setState((s) => ({ ...s, status }))
    })
    es.addEventListener('done', (e) => {
      const d = JSON.parse((e as MessageEvent).data) as { status: DumpStatus; job?: DumpJob }
      setState((s) => ({
        ...s,
        status: d.status,
        job: d.job ?? s.job,
        connected: false,
        progress: d.job ? { tables_total: d.job.tables_total, tables_done: d.job.tables_done, rows_done: d.job.rows_done, current_table: '' } : s.progress,
      }))
      es.close()
    })

    return () => es.close()
  }, [jobId])

  return state
}
