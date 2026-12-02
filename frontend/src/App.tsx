import { useEffect, useRef, useState } from 'react'
import { poligonApi } from './api/poligon'
import { Header } from './components/Header'
import { HistoryPage } from './components/HistoryPage'
import { OverviewPage } from './components/OverviewPage'
import { ScenarioForm } from './components/ScenarioForm'
import { ScenarioReportPage } from './components/ScenarioReportPage'
import { ScenariosPage } from './components/ScenariosPage'
import { navigation } from './data/navigation'
import type { Catalog, Run, RunConfig, RunReport } from './types/poligon'

type Resource<T> = { data?: T; loading: boolean; error?: string }
type Loaded<T> = Omit<Resource<T>, 'loading'> & { revision: number }
type ReportResource = Loaded<RunReport | null> & { id: string }

const getRoute = () => window.location.hash.slice(1) || 'overview'
const errorMessage = (error: unknown) => error instanceof Error ? error.message : 'Неизвестная ошибка.'

function getRunId(route: string) {
  if (!route.startsWith('run/')) return ''
  try {
    return decodeURIComponent(route.slice(4))
  } catch {
    return ''
  }
}

function useResource<T>(load: (signal: AbortSignal) => Promise<T>, revision: number) {
  const [resource, setResource] = useState<Loaded<T>>({ revision: -1 })

  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    load(signal)
      .then(data => {
        if (!signal.aborted) setResource({ data, revision })
      })
      .catch(error => {
        if (!signal.aborted) setResource(previous => ({
          data: previous.data, revision, error: errorMessage(error),
        }))
      })
    return () => controller.abort()
  }, [load, revision])

  const loading = resource.revision !== revision
  return { data: resource.data, error: loading ? undefined : resource.error, loading }
}

function useReport(id: string, revision: number) {
  const [resource, setResource] = useState<ReportResource>()

  useEffect(() => {
    if (!id) return
    const controller = new AbortController()
    const { signal } = controller
    let timer: number | undefined
    let poll = false

    async function load() {
      try {
        const data = await poligonApi.report(id, signal)
        if (signal.aborted) return
        setResource({ id, data, revision })
        poll = data?.run.status === 'queued' || data?.run.status === 'running'
      } catch (error) {
        if (signal.aborted) return
        setResource(previous => ({
          id, data: previous?.id === id ? previous.data : undefined, revision, error: errorMessage(error),
        }))
      }
      if (poll) timer = window.setTimeout(() => { void load() }, 2500)
    }

    void load()
    return () => {
      controller.abort()
      window.clearTimeout(timer)
    }
  }, [id, revision])

  if (resource?.id !== id) return { loading: Boolean(id) }
  const loading = resource.revision !== revision
  return { data: resource.data, error: loading ? undefined : resource.error, loading }
}

function DataNotice({ resource, label }: { resource: Resource<unknown>; label: string }) {
  if (resource.error) return <p className="notice notice-error" role="alert">{label}. {resource.error}</p>
  return resource.loading
    ? <p className="notice" role="status">{resource.data === undefined ? 'Загрузка данных…' : 'Обновление данных…'}</p>
    : null
}

export function App() {
  const [route, setRoute] = useState(getRoute)
  const [config, setConfig] = useState<RunConfig | null>(null)
  const [pending, setPending] = useState(false)
  const submitting = useRef(false)
  const [submitError, setSubmitError] = useState('')
  const [revision, setRevision] = useState(0)
  const [runsRevision, setRunsRevision] = useState(0)
  const catalog = useResource<Catalog>(poligonApi.catalog, revision)
  const history = useResource<Run[]>(poligonApi.runs, revision + runsRevision)
  const reportRoute = route.startsWith('run/')
  const runId = getRunId(route)
  const report = useReport(runId, revision)
  const section = reportRoute ? 'history' : navigation.find(item => item.section === route)?.section ?? 'overview'
  const canStart = Boolean(catalog.data?.scenarios.length && catalog.data.agentVersions.length)
  const reportRun = report.data?.run
  const canRepeat = Boolean(reportRun && catalog.data?.scenarios.some(item => item.id === reportRun.scenarioId)
    && catalog.data.agentVersions.includes(reportRun.agent))

  useEffect(() => {
    const update = () => {
      const next = getRoute()
      setRoute(next)
      if (next === 'history' || next === 'overview') setRunsRevision(value => value + 1)
      setConfig(null)
      window.scrollTo(0, 0)
      document.getElementById('main')?.focus({ preventScroll: true })
    }
    window.addEventListener('hashchange', update)
    return () => window.removeEventListener('hashchange', update)
  }, [])

  const historyHasActiveRuns = history.data?.some(run => run.status === 'queued' || run.status === 'running')
  useEffect(() => {
    if (reportRoute || section === 'scenarios' || !historyHasActiveRuns || history.loading) return
    const timer = window.setTimeout(() => setRunsRevision(value => value + 1), 2500)
    return () => window.clearTimeout(timer)
  }, [history.data, history.loading, historyHasActiveRuns, reportRoute, section])

  function openForm(scenarioId = catalog.data?.scenarios[0]?.id, agent = catalog.data?.agentVersions[0]) {
    if (!catalog.data || !scenarioId || !agent || submitting.current) return
    if (!catalog.data.scenarios.some(item => item.id === scenarioId) || !catalog.data.agentVersions.includes(agent)) return
    setSubmitError('')
    setConfig({ scenarioId, agent })
  }

  async function startRun(selection: RunConfig) {
    if (submitting.current) return
    const submittedFrom = getRoute()
    submitting.current = true
    setPending(true)
    setSubmitError('')
    try {
      const { id } = await poligonApi.start(selection)
      setConfig(null)
      setRunsRevision(value => value + 1)
      if (getRoute() === submittedFrom) window.location.hash = 'run/' + encodeURIComponent(id)
    } catch (error) {
      setSubmitError('Не удалось запустить прогон. ' + errorMessage(error))
    } finally {
      submitting.current = false
      setPending(false)
    }
  }

  const refresh = () => setRevision(value => value + 1)
  const mainResource = reportRoute ? report : section === 'scenarios' ? catalog : history

  return (
    <>
      <a className="skip-link" href="#main" onClick={event => {
        event.preventDefault()
        document.getElementById('main')?.focus()
      }}>Перейти к содержимому</a>
      <Header section={section} />
      <main id="main" className="container workspace" tabIndex={-1}>
        <div className="workspace-toolbar">
          <nav className="breadcrumb" aria-label="Хлебные крошки">
            <span>Рабочая область</span><span aria-hidden="true">/</span>
            {reportRoute ? <><a href="#history">История прогонов</a><span aria-hidden="true">/</span><span aria-current="page">Отчёт</span></>
              : <span aria-current="page">{navigation.find(item => item.section === section)?.label}</span>}
          </nav>
          <button type="button" className="secondary refresh" onClick={refresh} disabled={mainResource.loading}>
            Обновить
          </button>
        </div>
        {reportRoute ? <>
          <DataNotice resource={report} label="Не удалось загрузить отчёт" />
          {report.data ? <>
            {catalog.error && <DataNotice resource={catalog} label="Не удалось загрузить каталог для повтора" />}
            <ScenarioReportPage key={runId} report={report.data} canRepeat={canRepeat && !pending}
              onRepeat={() => openForm(report.data?.run.scenarioId, report.data?.run.agent)} />
          </> : <div className="page-heading">
            <h1>Отчёт о прогоне</h1>
            {(!runId || report.data === null) && <p>Прогон не найден. После перезапуска демо-сервера новые записи удаляются.</p>}
            <a href="#history">Открыть историю прогонов</a>
          </div>}
        </> : section === 'history' ? <>
          <DataNotice resource={history} label="Не удалось загрузить историю прогонов" />
          <HistoryPage runs={history.data} />
        </> : section === 'scenarios' ? <>
          <DataNotice resource={catalog} label="Не удалось загрузить каталог сценариев" />
          <ScenariosPage scenarios={catalog.data?.scenarios} runs={history.data} canStart={canStart && !pending} onStart={openForm} />
        </> : <>
          <DataNotice resource={history} label="Не удалось загрузить историю прогонов" />
          {catalog.error && <DataNotice resource={catalog} label="Не удалось загрузить каталог для запуска" />}
          {catalog.data && !canStart && <p className="notice" role="status">В каталоге пока нет сценариев или версий агента для запуска.</p>}
          <OverviewPage runs={history.data} canStart={canStart && !pending} onStart={() => openForm()} />
        </>}
      </main>
      {config && catalog.data && <ScenarioForm initial={config} catalog={catalog.data} pending={pending} error={submitError}
        onClose={() => setConfig(null)} onSubmit={startRun} />}
    </>
  )
}
