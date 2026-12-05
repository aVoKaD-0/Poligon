import { useState } from 'react'
import { statusLabels, verdictLabels } from '../data/statusLabels'
import type { RunSummary, RunStatus } from '../types/poligon'
import { RunTable } from './RunTable'

export function HistoryPage({ runs }: { runs?: RunSummary[] }) {
  const [query, setQuery] = useState('')
  const [status, setStatus] = useState('all')
  const [verdict, setVerdict] = useState('all')
  const [agent, setAgent] = useState('')
  const [order, setOrder] = useState('new')
  const search = query.trim().toLocaleLowerCase('ru')
  const versions = new Map(runs?.map(run => [run.agent_version_id, run.agent]))
  const matches = runs?.filter(run => (status === 'all' || status === run.status)
    && (verdict === 'all' || (run.verdict ?? 'none') === verdict)
    && (!agent || agent === run.agent_version_id)
    && ['#' + run.id, run.scenarioName, run.agent, run.agent_version_id].some(value => value.toLocaleLowerCase('ru').includes(search)))
    .sort((a, b) => order === 'new'
      ? Date.parse(b.created_at) - Date.parse(a.created_at)
      : Date.parse(a.created_at) - Date.parse(b.created_at))
  const filtered = Boolean(search || status !== 'all' || verdict !== 'all' || agent)

  return (
    <>
      <div className="page-heading"><h1>История прогонов</h1><p>Найдите прогон по сценарию, версии агента или идентификатору.</p></div>
      {matches && <>
        <div className="filters">
          <label>Поиск прогонов <input type="search" value={query} onChange={event => setQuery(event.target.value)} placeholder="Сценарий, версия или ID" /></label>
          <label>Статус <select value={status} onChange={event => setStatus(event.target.value)}>
            <option value="all">Все статусы</option>
            {(Object.keys(statusLabels).filter(key => key !== 'evaluating') as RunStatus[]).map(key => <option key={key} value={key}>{statusLabels[key]}</option>)}
          </select></label>
          <label>Вердикт <select value={verdict} onChange={event => setVerdict(event.target.value)}>
            <option value="all">Все вердикты</option>
            <option value="none">Пока без вердикта</option>
            {Object.entries(verdictLabels).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
          </select></label>
          <label>Версия агента <select value={agent} onChange={event => setAgent(event.target.value)}>
            <option value="">Все версии</option>
            {agent && !versions.has(agent) && <option value={agent}>{agent}</option>}
            {[...versions].map(([id, name]) => <option key={id} value={id}>{name}</option>)}
          </select></label>
          <label>Порядок <select value={order} onChange={event => setOrder(event.target.value)}>
            <option value="new">Сначала новые</option><option value="old">Сначала старые</option>
          </select></label>
          {(query || filtered || order !== 'new') && <button className="secondary" onClick={() => {
            setQuery('')
            setStatus('all')
            setVerdict('all')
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
