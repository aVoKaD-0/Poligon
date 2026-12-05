import { useState } from 'react'
import { stringField } from '../types/poligon'
import type { ResourceWithVersions, RunSummary } from '../types/poligon'

export function ScenariosPage({ scenarios, runs, canStart, onStart }: {
  scenarios?: ResourceWithVersions[]
  runs?: RunSummary[]
  canStart: (scenarioId: string) => boolean
  onStart: (scenarioId: string) => void
}) {
  const [query, setQuery] = useState('')
  const [coverage, setCoverage] = useState('all')
  const search = query.trim().toLocaleLowerCase('ru')
  const tried = new Set(runs?.flatMap(run => run.scenario_version_ids))
  const matches = scenarios?.filter(scenario => {
    const hasRun = scenario.versions.some(version => tried.has(version.id))
    return !scenario.archived && (!runs || coverage === 'all' || (coverage === 'with-runs' ? hasRun : !hasRun))
      && [scenario.title, scenario.id, ...scenario.versions.flatMap(version => [
        version.id, stringField(version.definition, 'title'), stringField(version.definition, 'client_goal'),
      ])].some(value => value?.toLocaleLowerCase('ru').includes(search))
  })

  return (
    <>
      <div className="page-heading"><h1>Сценарии</h1><p>Сценарии выбранного проекта и их опубликованные версии.</p></div>
      {matches && <>
        <div className="filters">
          <label>Поиск сценариев
            <input type="search" value={query} onChange={event => setQuery(event.target.value)} placeholder="Название, цель или ID" />
          </label>
          {runs && <label>Наличие прогонов
            <select value={coverage} onChange={event => setCoverage(event.target.value)}>
              <option value="all">Все сценарии</option>
              <option value="with-runs">С прогонами</option>
              <option value="without-runs">Без прогонов</option>
            </select>
          </label>}
          {(query || coverage !== 'all') && <button className="secondary" onClick={() => {
            setQuery('')
            setCoverage('all')
          }}>Сбросить</button>}
        </div>
        <p className="result-count" role="status">Найдено сценариев: <span className="mono">{matches.length}</span></p>
        {!matches.length && <p className="empty panel">{query || coverage !== 'all' ? 'Сценарии по этим условиям не найдены.' : 'Сценариев пока нет.'}</p>}
        <div className="scenario-grid">
          {matches.map(scenario => {
            const published = scenario.versions.filter(version => version.status === 'published')
              .sort((a, b) => b.version_number - a.version_number)
            const latest = published[0]
            const goal = latest && stringField(latest.definition, 'client_goal')
            return <article className="panel scenario-card" key={scenario.id}>
              <h2>{scenario.title}</h2>
              {goal && <p>{goal}</p>}
              {latest ? <details>
                <summary>Опубликованные версии</summary>
                <ul>{published.map(version => {
                  const title = stringField(version.definition, 'title')
                  return <li key={version.id}>v{version.version_number}{title && ' · ' + title}</li>
                })}</ul>
              </details> : <p>Пока нет опубликованных версий.</p>}
              <button className="secondary" disabled={!latest || !canStart(scenario.id)} onClick={() => onStart(scenario.id)}>Настроить прогон</button>
            </article>
          })}
        </div>
      </>}
    </>
  )
}
