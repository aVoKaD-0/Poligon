import { useState } from 'react'
import type { RunEvent, RunReport } from '../types/poligon'
import { Status } from './RunTable'

interface ScenarioReportProps {
  report: RunReport
  canRepeat: boolean
  onRepeat: () => void
}

const views = ['Хронология', 'Диалог', 'Вызовы API', 'Проверки', 'Результат'] as const
type View = typeof views[number]

const eventFilters: Record<Exclude<View, 'Результат'>, (event: RunEvent) => boolean> = {
  'Хронология': () => true,
  'Диалог': event => event.source === 'Клиент' || event.source === 'Агент',
  'Вызовы API': event => event.source === 'API',
  'Проверки': event => event.source === 'Стенд',
}

const emptyMessages: Record<Exclude<View, 'Результат'>, string> = {
  'Хронология': 'В отчёте пока нет событий.',
  'Диалог': 'В отчёте пока нет сообщений клиента и агента.',
  'Вызовы API': 'В отчёте пока нет событий API.',
  'Проверки': 'В отчёте пока нет событий стенда.',
}

export function ScenarioReportPage({ report: { run, expected, actual, events }, canRepeat, onRepeat }: ScenarioReportProps) {
  const [view, setView] = useState<View>('Хронология')
  const visibleEvents = view === 'Результат' ? [] : events.filter(eventFilters[view])
  const active = run.status === 'queued' || run.status === 'running'

  return (
    <>
      <div className="page-heading report-heading">
        <div>
          <p className="mono run-id">#{run.id}</p>
          <h1>{run.scenarioName}</h1>
          <div className="report-meta"><span role="status"><Status status={run.status} /></span><code>{run.agent}</code>
            {run.duration !== null && <span className="mono">{run.duration} с</span>}
          </div>
        </div>
        <button className="primary" disabled={!canRepeat} onClick={onRepeat}>Повторить прогон</button>
      </div>
      {active && <p className="notice" role="status">Новые события появятся автоматически.</p>}
      <div className="report-navigation" role="group" aria-label="Раздел отчёта">
        {views.map(label => <button key={label} type="button" aria-pressed={view === label}
          aria-controls="report-content" onClick={() => setView(label)}>{label}</button>)}
      </div>
      <section id="report-content" className="report-content" aria-labelledby="report-section-heading">
        <h2 id="report-section-heading">{view}</h2>
        {(view === 'Результат' || view === 'Хронология') && <div className="report-grid">
          <section className="panel report-panel"><h3>Ожидаемый результат</h3><p>{expected}</p></section>
          <section className={'panel report-panel ' + (run.status === 'defect' || run.status === 'error' ? 'warning-panel' : '')}>
            <h3>Фактический результат</h3><p>{actual ?? 'Результат появится после завершения прогона.'}</p>
          </section>
        </div>}
        {view === 'Проверки' && <p className="checks-note">Сообщения стенда о ходе прогона и проверках.</p>}
        {view !== 'Результат' && (!visibleEvents.length
          ? <p className="empty panel">{emptyMessages[view]}</p>
          : <ol className="timeline panel">
            {visibleEvents.map((event, index) => (
              <li className={event.warning ? 'event-warning' : undefined} key={index}>
                <span className="mono event-time">{event.time}</span>
                <div><strong>{event.source}</strong>{event.operation && <code className="operation">{event.operation}</code>}
                  <p>{event.message}</p>{event.parameters && <code className="parameters">{event.parameters}</code>}
                </div>
              </li>
            ))}
          </ol>)}
      </section>
    </>
  )
}
