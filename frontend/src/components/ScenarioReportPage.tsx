import { lines } from '../v22/report'
import { useCallback, useState } from 'react'
import type { Session } from '../api/platform.generated'
import { PlatformError } from '../api/poligon'
import type { PlatformApi } from '../api/poligon'
import { useLoad } from '../api/useLoad'
import { isActive } from '../data/statusLabels'
import { stringField, versionChoices } from '../types/poligon'
import type { Catalog, RunSummary } from '../types/poligon'
import { DataNotice } from './DataNotice'
import { Status, Verdict } from './RunTable'

const views = ['Хронология', 'Диалог', 'Вызовы API', 'Проверки', 'Результат'] as const
type View = typeof views[number]
type Entry = Record<string, unknown>

const eventNames: Record<string, string> = {
  'agent.message': 'Агент',
  'client.message': 'Клиент',
  'tool.request': 'Вызов инструмента',
  'tool.result': 'Ответ инструмента',
  'tool.skipped': 'Пропущенный вызов',
  'simulation.status': 'Симуляция',
  'session.ended': 'Завершение сессии',
  'session.error': 'Компонент сообщил об ошибке',
}
const checkLabels: Record<string, string> = {
  pass: 'Пройдена', fail: 'Дефект', inconclusive: 'Недостаточно данных',
  error: 'Ошибка', not_applicable: 'Неприменима',
}

function object(value: unknown): Entry {
  return typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Entry : {}
}

function display(value: unknown) {
  return typeof value === 'string' ? value : JSON.stringify(value, null, 2)
}

export function ScenarioReportPage({ api, run, catalog, revision, canWrite, retry, onRepeat }: {
  api: PlatformApi; run: RunSummary; catalog?: Catalog; revision: number
  canWrite: boolean; retry: { pending: boolean; error: string }; onRepeat: () => void
}) {
  const [view, setView] = useState<View>('Хронология')
  const [chosenSession, setChosenSession] = useState('')
  const active = isActive(run.status)
  const loadSessions = useCallback((signal: AbortSignal) =>
    api.sessions(run.project_id, run.id, signal), [api, run.project_id, run.id])
  const sessions = useLoad(loadSessions, revision)
  const selected = sessions.data?.find(session => session.id === chosenSession) ?? sessions.data?.[0]
  const scenarioNames = new Map(catalog && versionChoices(catalog.scenarios, true).map(item => [item.id, item.label]))

  return <>
    <div className="page-heading report-heading">
      <div>
        <p className="mono run-id">#{run.id}</p>
        <h1>Отчёт о прогоне</h1>
        <p className="report-scenarios">{run.scenarioName}</p>
        <div className="report-meta">
          <span role="status">Статус <Status status={run.status} /></span>
          <span>Вердикт <Verdict verdict={run.verdict} /></span>
          <code>{run.agent}</code>{run.duration !== null && <span className="mono">{run.duration} с</span>}
        </div>
      </div>
      {canWrite && <button className="primary" disabled={active || retry.pending} onClick={onRepeat}>
        {retry.pending ? 'Запускаем…' : 'Повторить прогон'}
      </button>}
    </div>
    {retry.error && <p className="notice notice-error" role="alert">Не удалось повторить прогон. {retry.error}</p>}
    {active && <p className="notice" role="status">Статус и события обновляются автоматически.</p>}
    <div className="report-navigation" role="group" aria-label="Раздел отчёта">
      {views.map(label => <button key={label} type="button" aria-pressed={view === label}
        aria-controls="report-content" onClick={() => setView(label)}>{label}</button>)}
    </div>
    <section id="report-content" className="report-content" aria-labelledby="report-section-heading">
      <h2 id="report-section-heading">{view}</h2>
      {view === 'Результат'
        ? active ? <p className="empty panel">Итоговый отчёт появится после завершения прогона.</p>
          : <RunResult api={api} run={run} revision={revision} />
        : <>
          <DataNotice resource={sessions} label="Не удалось загрузить сессии" />
          {sessions.data?.length === 0 && <p className="empty panel">У прогона пока нет сессий.</p>}
          {selected && <div className="session-controls">
            <label>Сессия
              <select value={selected.id} onChange={event => setChosenSession(event.target.value)}>
                {sessions.data?.map((session, index) => <option key={session.id} value={session.id}>
                  {index + 1}. {scenarioNames.get(session.scenario_version_id) || session.scenario_version_id}
                </option>)}
              </select>
            </label>
            <span>Статус <Status status={selected.status} /></span>
            <span>Вердикт <Verdict verdict={selected.verdict} /></span>
          </div>}
          {selected && (view === 'Проверки'
            ? <SessionChecks key={selected.id} api={api} session={selected} revision={revision} />
            : <SessionEvents key={selected.id + ':' + selected.current_attempt_no} api={api} session={selected} revision={revision} view={view} />)}
        </>}
    </section>
  </>
}

function RunResult({ api, run, revision }: { api: PlatformApi; run: RunSummary; revision: number }) {
  const load = useCallback(async (signal: AbortSignal) => {
    try {
      return await api.report(run.project_id, run.id, signal)
    } catch (error) {
      if (error instanceof PlatformError && error.status === 404) return null
      throw error
    }
  }, [api, run.project_id, run.id])
  const report = useLoad(load, revision)
  const data = report.data
  return <>
    <DataNotice resource={report} label="Не удалось загрузить итоговый отчёт" />
    {data === null && <p className="empty panel">Отчёт ещё не сформирован. Нажмите «Обновить», чтобы проверить снова.</p>}
    {data && <div className="report-grid">
      <section className="panel report-panel">
        <h3>Итог по сессиям</h3>
        <dl className="report-facts">
          <dt>Всего сессий</dt><dd>{data.run.session_count}</dd>
          <dt>Успешные из учтённых</dt><dd>{data.pass_rate.passed} / {data.pass_rate.denominator}</dd>
          <dt>Недостаточно данных</dt><dd>{data.pass_rate.inconclusive}</dd>
          <dt>Исключено из расчёта</dt><dd>{data.pass_rate.excluded}</dd>
        </dl>
      </section>
      <section className="panel report-panel">
        <h3>Итог по проверкам</h3>
        {Object.keys(data.assertion_counts).length === 0 ? <p>В отчёте нет результатов проверок.</p>
          : <ul>{Object.entries(data.assertion_counts).map(([key, count]) => {
            const [group, status] = key.split('.')
            const title = group === 'required' ? 'Обязательные' : group === 'optional' ? 'Дополнительные' : group
            return <li key={key}>{title} · {checkLabels[status] || status} — {count}</li>
          })}</ul>}
      </section>
    </div>}
  </>
}

function SessionChecks({ api, session, revision }: { api: PlatformApi; session: Session; revision: number }) {
  const load = useCallback((signal: AbortSignal) =>
    api.assessment(session.project_id, session.id, signal), [api, session.project_id, session.id])
  const resource = useLoad(load, revision)
  const value = object(resource.data?.assessment)
  const assertions = Array.isArray(value.assertions) ? value.assertions.map(object) : []
  return <>
    <DataNotice resource={resource} label="Не удалось загрузить проверки" />
    {resource.data && !assertions.length && <p className="empty panel">У этой сессии пока нет результатов проверок.</p>}
    {assertions.length > 0 && <ol className="assertion-list">
      {assertions.map((assertion, index) => {
        const name = stringField(assertion, 'assertion_id') || stringField(assertion, 'rule_id') || 'Проверка ' + (index + 1)
        const status = stringField(assertion, 'status')
        return <li className="panel report-panel" key={name + ':' + index}>
          <h3>{name} {status && <span className={'status ' + status}>{checkLabels[status] || status}</span>}</h3>
          {assertion.reason !== undefined && <p>{display(assertion.reason)}</p>}
          {assertion.expected !== undefined && <div><strong>Ожидалось</strong><pre>{display(assertion.expected)}</pre></div>}
          {assertion.actual !== undefined && <div><strong>Получено</strong><pre>{display(assertion.actual)}</pre></div>}
        </li>
      })}
    </ol>}
  </>
}

function SessionEvents({ api, session, revision, view }: {
  api: PlatformApi; session: Session; revision: number; view: 'Хронология' | 'Диалог' | 'Вызовы API'
}) {
  const attempt = Math.max(1, session.current_attempt_no)
  const load = useCallback((signal: AbortSignal) =>
    api.events(session.project_id, session.id, attempt, signal), [api, session.project_id, session.id, attempt])
  const resource = useLoad(load, revision)
  const records = resource.data?.map(row => {
    const event = object(row.payload).event_kind ? object(row.payload) : row
    return { row, event, text: lines(event.payload), kind: stringField(event, 'event_kind') || 'Событие' }
  }).filter(({ kind, text }) => view === 'Хронология'
    || (view === 'Диалог' ? text.length > 0 && (kind === 'client.message' || kind === 'agent.message') : kind === 'tool.request'))

  return <>
    <DataNotice resource={resource} label="Не удалось загрузить события сессии" />
    {records?.length === 0 && <p className="empty panel">В этом разделе пока нет событий.</p>}
    {records && records.length > 0 && <ol className="timeline panel">
      {records.map(({ row, event, kind, text }, index) => {
        const payload = object(event.payload)
        const request = kind === 'tool.request'
        const seq = stringField(row, 'session_seq') ?? String(index + 1)
        const time = stringField(event, 'occurred_at')
        const message = kind === 'agent.message' || kind === 'client.message'
        return <li key={stringField(row, 'producer_event_id') ?? seq}>
          <span className="mono event-time">#{seq}</span>
          <div>
            <strong>{eventNames[kind] ?? kind}</strong>
            {time && <time className="event-at" dateTime={time}>{new Date(time).toLocaleTimeString('ru-RU')}</time>}
            {message ? text.length ? text.map((line,i)=><p key={i} className="message-text">{line}</p>) : <small>Без текста</small>
              : request ? <>
                {typeof payload.name === 'string' && <p>{payload.name}</p>}
                {payload.arguments !== undefined && <pre>{display(payload.arguments)}</pre>}
              </> : Object.keys(payload).length > 0 && <pre>{display(payload)}</pre>}
          </div>
        </li>
      })}
    </ol>}
  </>
}
