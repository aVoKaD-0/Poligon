import { useState } from 'react'
import { statusLabels } from '../data/statusLabels'
import type { Run, RunStatus } from '../types/poligon'
import { RunTable } from './RunTable'

export function HistoryPage({ runs }: { runs?: Run[] }) {
  const [query, setQuery] = useState('')
  const [status, setStatus] = useState('all')
  const [agent, setAgent] = useState('')
  const [order, setOrder] = useState('new')
  const search = query.trim().toLocaleLowerCase('ru')
  const versions = [...new Set(runs?.map(run => run.agent))].sort()
  const matches = runs?.filter(run => (status === 'all' || status === run.status)
    && (!agent || agent === run.agent)
    && ['#' + run.id, run.scenarioName, run.agent].some(value => value.toLocaleLowerCase('ru').includes(search)))
    .sort((a, b) => order === 'new'
      ? Date.parse(b.startedAt) - Date.parse(a.startedAt)
      : Date.parse(a.startedAt) - Date.parse(b.startedAt))
  const filtered = Boolean(search || status !== 'all' || agent)

  return (
    <>
      <div className="page-heading"><h1>История прогонов</h1><p>Найдите прогон по сценарию, версии агента или идентификатору.</p></div>
      {matches && <>
        <div className="filters">
          <label>Поиск прогонов <input type="search" value={query} onChange={event => setQuery(event.target.value)} placeholder="Сценарий, версия или ID" /></label>
          <label>Статус <select value={status} onChange={event => setStatus(event.target.value)}>
            <option value="all">Все статусы</option>
            {(Object.keys(statusLabels) as RunStatus[]).map(key => <option key={key} value={key}>{statusLabels[key]}</option>)}
          </select></label>
          <label>Версия агента <select value={agent} onChange={event => setAgent(event.target.value)}>
            <option value="">Все версии</option>
            {agent && !versions.includes(agent) && <option value={agent}>{agent}</option>}
            {versions.map(version => <option key={version}>{version}</option>)}
          </select></label>
          <label>Порядок <select value={order} onChange={event => setOrder(event.target.value)}>
            <option value="new">Сначала новые</option><option value="old">Сначала старые</option>
          </select></label>
          {(query || filtered || order !== 'new') && <button className="secondary" onClick={() => {
            setQuery('')
            setStatus('all')
            setAgent('')
            setOrder('new')
          }}>Сбросить</button>}
        </div>
        <p className="result-count" role="status">Найдено прогонов: <span className="mono">{matches.length}</span></p>
        <RunTable runs={matches} emptyMessage={filtered ? 'Прогоны по этим условиям не найдены.' : undefined} />
      </>}
    </>
  )
}
