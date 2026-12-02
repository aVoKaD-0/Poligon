import { useState } from 'react'
import type { Run, Scenario } from '../types/poligon'

interface ScenariosProps {
  scenarios?: Scenario[]
  runs?: Run[]
  canStart: boolean
  onStart: (scenarioId: string) => void
}

export function ScenariosPage({ scenarios, runs, canStart, onStart }: ScenariosProps) {
  const [query, setQuery] = useState('')
  const [coverage, setCoverage] = useState('all')
  const search = query.trim().toLocaleLowerCase('ru')
  const tried = new Set(runs?.map(run => run.scenarioId))
  const matches = scenarios?.filter(scenario => {
    const hasRun = tried.has(scenario.id)
    return (!runs || coverage === 'all' || (coverage === 'with-runs' ? hasRun : !hasRun))
      && [scenario.name, scenario.id, scenario.description, scenario.expected]
        .some(value => value.toLocaleLowerCase('ru').includes(search))
  })

  return (
    <>
      <div className="page-heading"><h1>Сценарии</h1><p>Выберите, какое поведение агента проверить в тестовой CRM.</p></div>
      {matches && <>
        <div className="filters">
          <label>Поиск сценариев
            <input type="search" value={query} onChange={event => setQuery(event.target.value)} placeholder="Название, описание или ID" />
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
        {!matches.length && <p className="empty panel">{scenarios?.length ? 'Сценарии по этим условиям не найдены.' : 'Сценариев пока нет.'}</p>}
        <div className="scenario-grid">
          {matches.map(scenario => (
            <article className="panel scenario-card" key={scenario.id}>
              <h2>{scenario.name}</h2><p>{scenario.description}</p>
              <details>
                <summary>Ожидаемый результат</summary>
                <p>{scenario.expected}</p>
              </details>
              <button className="secondary" disabled={!canStart} onClick={() => onStart(scenario.id)}>Настроить прогон</button>
            </article>
          ))}
        </div>
      </>}
    </>
  )
}
