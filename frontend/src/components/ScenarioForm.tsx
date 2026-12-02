import { useEffect, useRef, useState } from 'react'
import type { Catalog, RunConfig } from '../types/poligon'

interface ScenarioFormProps {
  initial: RunConfig
  catalog: Catalog
  pending: boolean
  error: string
  onClose: () => void
  onSubmit: (config: RunConfig) => void
}

export function ScenarioForm({ initial, catalog: { scenarios, agentVersions }, pending, error, onClose, onSubmit }: ScenarioFormProps) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [scenarioId, setScenarioId] = useState(initial.scenarioId)
  const [agent, setAgent] = useState(initial.agent)

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  const scenario = scenarios.find(item => item.id === scenarioId)
  const valid = Boolean(scenario && agentVersions.includes(agent))

  return (
    <dialog ref={dialog} aria-labelledby="form-title" onCancel={event => { event.preventDefault(); if (!pending) onClose() }}>
      <form onSubmit={event => { event.preventDefault(); if (!pending && valid) onSubmit({ scenarioId, agent }) }}>
        <h2 id="form-title">Новый прогон</h2>
        {error && <p className="notice notice-error" role="alert">{error}</p>}
        <label><span id="form-scenario-label">Сценарий</span>
          <select disabled={pending} aria-labelledby="form-scenario-label" value={scenarioId} onChange={event => setScenarioId(event.target.value)}>
            {!scenario && <option value={scenarioId}>Выберите доступный сценарий</option>}
            {scenarios.map(scenario => <option key={scenario.id} value={scenario.id}>{scenario.name}</option>)}
          </select>
        </label>
        <label><span id="form-agent-label">Версия агента</span>
          <select disabled={pending} aria-labelledby="form-agent-label" className="mono" value={agent} onChange={event => {
            const version = agentVersions.find(item => item === event.target.value)
            if (version) setAgent(version)
          }}>
            {!agentVersions.includes(agent) && <option value={agent}>Выберите доступную версию</option>}
            {agentVersions.map(version => <option key={version}>{version}</option>)}
          </select>
        </label>
        {scenario && <p className="form-expected"><strong>Ожидаемый результат</strong>{scenario.expected}</p>}
        <div className="form-actions">
          <button className="secondary" disabled={pending} type="button" onClick={onClose}>Отмена</button>
          <button className="primary" disabled={pending || !valid} type="submit">{pending ? 'Запускаем…' : 'Запустить'}</button>
        </div>
      </form>
    </dialog>
  )
}
