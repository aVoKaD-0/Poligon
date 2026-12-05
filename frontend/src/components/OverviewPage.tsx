import type { RunSummary } from '../types/poligon'
import { RunTable } from './RunTable'
import { WireframeMesh } from './WireframeMesh'

interface OverviewProps {
  runs?: RunSummary[]
  canStart: boolean
  onStart: () => void
}

export function OverviewHero({ description, onStart, disabled = false }: {
  description: string
  onStart: () => void
  disabled?: boolean
}) {
  return (
    <section className="hero" aria-labelledby="hero-title">
      <WireframeMesh />
      <div className="hero-content">
        <p className="eyebrow">Испытательный стенд</p>
        <h1 id="hero-title">Обзор стенда</h1>
        <p className="hero-description">{description}</p>
        <button type="button" className="primary" disabled={disabled} onClick={onStart}>
          <svg width="17" height="17" viewBox="0 0 18 18" fill="none" aria-hidden="true"><path d="M5 2.5L15 9 5 15.5V2.5Z" stroke="currentColor" strokeWidth="1.5" /></svg>
          Создать прогон
        </button>
      </div>
    </section>
  )
}

export function OverviewPage({ runs, canStart, onStart }: OverviewProps) {
  const records = runs ?? []
  const passed = records.filter(run => run.verdict === 'pass').length
  const defects = records.filter(run => run.verdict === 'fail').length
  const measured = records.flatMap(run => run.duration === null ? [] : [run.duration])
  const duration = measured.length ? Math.round(measured.reduce((total, seconds) => total + seconds, 0) / measured.length) : '—'
  const recent = records.slice(0, 16).reverse()
  const metrics = [
    { label: 'Всего прогонов', value: runs?.length ?? '—', unit: '', color: 'blue', bars: [] },
    { label: 'Успешность', value: passed + defects ? Math.round(passed * 100 / (passed + defects)) : '—', unit: passed + defects ? '%' : '', hint: 'Успешные из прогонов с вердиктом', color: 'mint', bars: recent.map(run => run.verdict === 'pass' ? 90 : 6) },
    { label: 'С дефектами', value: runs ? defects : '—', unit: '', color: 'amber', bars: recent.map(run => run.verdict === 'fail' ? 90 : 6) },
    { label: 'Среднее время', value: duration, unit: measured.length ? ' с' : '', hint: 'По прогонам с указанным временем', color: 'violet', bars: recent.map(run => Math.min((run.duration ?? 0) * 3, 100)) },
  ]
  return (
    <>
      <OverviewHero disabled={!canStart} onStart={onStart}
        description="Проверьте, совпадает ли ответ ИИ-агента с результатом в тестовой среде." />
      <section className="block" aria-labelledby="metrics-title">
        <div className="section-heading"><h2 id="metrics-title">Показатели стенда</h2><span>По выбранному проекту</span></div>
        <div className="metric-grid">
          {metrics.map(metric => (
            <article className="metric panel" key={metric.label}>
              <p>{metric.label}</p>
              <div className="metric-bottom">
                <strong className="mono">{metric.value}{metric.unit}</strong>
                {metric.bars.length > 0 && <div className={'spark ' + metric.color} aria-hidden="true">
                  {metric.bars.map((height, index) => <i key={index} style={{ height: height + '%', opacity: .42 + index / 28 }} />)}
                </div>}
              </div>
              {metric.hint && <p className="metric-hint">{metric.hint}</p>}
            </article>
          ))}
        </div>
      </section>
      <section className="block" aria-labelledby="latest-title">
        <div className="section-heading"><h2 id="latest-title">Последние прогоны</h2><a href="#history">Вся история</a></div>
        {runs && <RunTable runs={runs.slice(0, 5)} />}
      </section>
    </>
  )
}
