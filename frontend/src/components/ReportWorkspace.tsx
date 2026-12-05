import { useCallback, useEffect, useRef, useState } from 'react'
import { idempotentAction } from '../api/idempotency'
import type { Profile } from '../api/platform.generated'
import { messageOf, PlatformError } from '../api/poligon'
import type { PlatformApi } from '../api/poligon'
import { useLoad } from '../api/useLoad'
import { isActive } from '../data/statusLabels'
import { summarizeRuns } from '../types/poligon'
import type { Catalog } from '../types/poligon'
import { DataNotice } from './DataNotice'
import { ScenarioReportPage } from './ScenarioReportPage'

export function ReportWorkspace({ api, profile, projectId, runId, canWrite, catalog, revision, onOpenRun }: {
  api: PlatformApi; profile: Profile; projectId: string; runId: string; canWrite: boolean
  catalog?: Catalog; revision: number; onOpenRun: (id: string) => void
}) {
  const [pollRevision, setPollRevision] = useState(0)
  const [retryState, setRetryState] = useState({ pending: false, error: '' })
  const retryPending = useRef(false)
  const alive = useRef(false)
  const loadRun = useCallback(async (signal: AbortSignal) => {
    if (!/^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/i.test(runId)) return null
    try {
      return await api.run(projectId, runId, signal)
    } catch (error) {
      if (error instanceof PlatformError && error.status === 404) return null
      throw error
    }
  }, [api, projectId, runId])
  const requestRevision = revision + pollRevision
  const resource = useLoad(loadRun, requestRevision)
  const run = resource.data ? summarizeRuns([resource.data], catalog)[0] : null
  const active = Boolean(run && isActive(run.status))

  useEffect(() => {
    alive.current = true
    return () => { alive.current = false }
  }, [])

  useEffect(() => {
    if (!active || resource.loading) return
    const timer = window.setTimeout(() => setPollRevision(value => value + 1), 2500)
    return () => window.clearTimeout(timer)
  }, [active, resource.loading, requestRevision])

  async function repeat() {
    if (!canWrite || !run || active || retryPending.current) return
    retryPending.current = true
    setRetryState({ pending: true, error: '' })
    try {
      const result = await idempotentAction(JSON.stringify([profile.id, projectId, 'retry', runId]), key =>
        api.retry(projectId, runId, profile.csrf_token, key))
      if (alive.current) onOpenRun(result.run_id)
    } catch (error) {
      if (alive.current) setRetryState({ pending: false, error: messageOf(error) })
    } finally {
      retryPending.current = false
    }
  }

  return <>
    <DataNotice resource={resource} label="Не удалось загрузить прогон" />
    {resource.data === null && <div className="page-heading">
      <h1>Отчёт о прогоне</h1><p>Прогон не найден в выбранном проекте.</p><a href="#history">Открыть историю прогонов</a>
    </div>}
    {run && <ScenarioReportPage api={api} run={run} catalog={catalog} revision={requestRevision}
      canWrite={canWrite} retry={retryState} onRepeat={repeat} />}
  </>
}
