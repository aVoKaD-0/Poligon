import { useCallback, useEffect, useRef, useState } from 'react'
import { idempotentAction } from '../api/idempotency'
import type { Profile, Project, RunInput } from '../api/platform.generated'
import { messageOf } from '../api/poligon'
import type { PlatformApi } from '../api/poligon'
import { useLoad } from '../api/useLoad'
import { navigation } from '../data/navigation'
import { isActive } from '../data/statusLabels'
import { summarizeRuns, versionChoices } from '../types/poligon'
import { DataNotice } from './DataNotice'
import { HistoryPage } from './HistoryPage'
import { OverviewPage } from './OverviewPage'
import { ReportWorkspace } from './ReportWorkspace'
import { ScenarioForm } from './ScenarioForm'
import { ScenariosPage } from './ScenariosPage'

export function ProjectWorkspace({ api, profile, project, canWrite, route, navigate }: {
  api: PlatformApi; profile: Profile; project: Project; canWrite: boolean; route: string; navigate: (next: string) => void
}) {
  const [revision, setRevision] = useState(0)
  const [runsRevision, setRunsRevision] = useState(0)
  const [form, setForm] = useState<{ route: string; scenarioId?: string }>()
  const [pending, setPending] = useState(false)
  const alive = useRef(false)
  const submitting = useRef(false)
  const [submitError, setSubmitError] = useState('')
  const loadCatalog = useCallback((signal: AbortSignal) => api.catalog(project.id, signal), [api, project.id])
  const loadRuns = useCallback((signal: AbortSignal) => api.runs(project.id, signal), [api, project.id])
  const catalog = useLoad(loadCatalog, revision)
  const history = useLoad(loadRuns, revision + runsRevision)
  const runs = history.data && summarizeRuns(history.data, catalog.data)

  const reportRoute = route.startsWith('run/')
  const runId = reportRoute ? route.slice(4) : ''
  const section = route === 'scenarios' ? 'scenarios' : route === 'history' || reportRoute ? 'history' : 'overview'
  const agentModes = new Set(catalog.data && versionChoices(catalog.data.agents).map(version => version.modality))
  const compatibleScenarios = new Set(catalog.data?.scenarios.filter(scenario =>
    versionChoices([scenario]).some(version => version.modality && agentModes.has(version.modality)))
    .map(scenario => scenario.id))
  const canStart = Boolean(canWrite && !catalog.error && compatibleScenarios.size
    && catalog.data?.evaluators.some(v => v.status === 'published'))

  useEffect(() => {
    alive.current = true
    return () => { alive.current = false }
  }, [])

  const activeRuns = history.data?.some(run => isActive(run.status))
  useEffect(() => {
    if (reportRoute || section === 'scenarios' || !activeRuns || history.loading) return
    const timer = window.setTimeout(() => setRunsRevision(value => value + 1), 3000)
    return () => window.clearTimeout(timer)
  }, [activeRuns, history.data, history.loading, reportRoute, section])

  function openForm(scenarioId?: string) {
    setSubmitError('')
    setForm({ route, scenarioId })
  }

  async function start(body: RunInput) {
    if (!canWrite || submitting.current) return
    submitting.current = true
    setPending(true)
    setSubmitError('')
    const sourceHash = window.location.hash
    const scope = JSON.stringify([profile.id, project.id, 'create', body])
    try {
      const result = await idempotentAction(scope, key => api.start(project.id, body, profile.csrf_token, key))
      if (alive.current) {
        setForm(undefined)
        setRunsRevision(value => value + 1)
        if (window.location.hash === sourceHash) navigate('run/' + encodeURIComponent(result.run_id))
      }
    } catch (error) {
      if (alive.current) setSubmitError('Не удалось запустить прогон. ' + messageOf(error))
    } finally {
      submitting.current = false
      if (alive.current) setPending(false)
    }
  }

  return <>
    <div className="workspace-toolbar">
      <nav className="breadcrumb" aria-label="Хлебные крошки">
        <span>Рабочая область</span><span aria-hidden="true">/</span>
        {reportRoute ? <><a href="#history">История прогонов</a><span aria-hidden="true">/</span>
          <span aria-current="page">Отчёт</span></> : <span aria-current="page">{navigation.find(item => item.section === section)?.label}</span>}
      </nav>
      <button type="button" className="secondary refresh" onClick={() => setRevision(value => value + 1)}>Обновить</button>
    </div>
    {reportRoute
      ? <ReportWorkspace key={runId} api={api} profile={profile} projectId={project.id} runId={runId}
        canWrite={canWrite} catalog={catalog.data} revision={revision} onOpenRun={id => {
          setRunsRevision(value => value + 1)
          navigate('run/' + encodeURIComponent(id))
        }} />
      : <>
        {section !== 'history' && <DataNotice resource={catalog} label="Не удалось загрузить версии проекта" />}
        <DataNotice resource={history} label="Не удалось загрузить историю прогонов" />
        {section !== 'history' && !canWrite && <p className="notice" role="status">У вас доступ к просмотру проекта. Для запуска нужна роль редактора или владельца.</p>}
        {section !== 'history' && canWrite && catalog.data && !canStart && !catalog.error
          && <p className="notice" role="status">Для запуска нужны совместимые опубликованные версии агента, сценария и оценщика.</p>}
        {section === 'history' ? <HistoryPage runs={runs} />
          : section === 'scenarios'
            ? <ScenariosPage scenarios={catalog.data?.scenarios} runs={runs} canStart={id => canStart && !pending && compatibleScenarios.has(id)} onStart={openForm} />
            : <OverviewPage runs={runs} canStart={canWrite && Boolean(catalog.data) && !catalog.error && !pending}
              onStart={() => openForm()} />}
      </>}
    {form?.route === route && catalog.data && canWrite && <ScenarioForm catalog={catalog.data}
      scenarioId={form.scenarioId} maxConcurrency={Math.min(20, project.concurrency)} pending={pending}
      canSubmit={canStart}
      error={submitError} onClose={() => setForm(undefined)} onSubmit={start} />}
  </>
}
