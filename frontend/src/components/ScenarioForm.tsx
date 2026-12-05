import { useEffect, useRef, useState } from 'react'
import type { RunInput } from '../api/platform.generated'
import { evaluatorLabel, versionChoices } from '../types/poligon'
import type { Catalog } from '../types/poligon'

export function ScenarioForm({ catalog, scenarioId, maxConcurrency, pending, canSubmit, error, onClose, onSubmit }: {
  catalog: Catalog
  scenarioId?: string
  maxConcurrency: number
  pending: boolean
  canSubmit: boolean
  error: string
  onClose: () => void
  onSubmit: (input: RunInput) => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const agents = versionChoices(catalog.agents)
  const scenarios = versionChoices(catalog.scenarios)
  const evaluators = catalog.evaluators.filter(version => version.status === 'published')
  const preferred = versionChoices(catalog.scenarios.filter(scenario => scenario.id === scenarioId))
  const suitable = (item: (typeof scenarios)[number]) => item.modality && agents.some(agent => agent.modality === item.modality)
  const initialScenario = preferred.find(suitable) ?? scenarios.find(suitable)
  const [agentId, setAgent] = useState(agents.find(item => item.modality === initialScenario?.modality)?.id ?? '')
  const [scenarioIds, setScenarioIds] = useState<string[]>(initialScenario ? [initialScenario.id] : [])
  const [evaluatorId, setEvaluator] = useState(evaluators[0]?.id ?? '')
  const [repeats, setRepeats] = useState('1')
  const [seed, setSeed] = useState('0')
  const [concurrency, setConcurrency] = useState('1')

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  const agent = agents.find(item => item.id === agentId)
  const compatible = scenarios.filter(item => agent?.modality && item.modality === agent.modality)
  const count = scenarioIds.length * Number(repeats)
  const valid = Boolean(agent && evaluators.some(item => item.id === evaluatorId) && scenarioIds.length
    && scenarioIds.length <= 100 && count <= 200
    && scenarioIds.every(id => compatible.some(item => item.id === id))
    && repeats !== '' && Number.isInteger(Number(repeats)) && Number(repeats) >= 1 && Number(repeats) <= 10
    && seed !== '' && Number.isSafeInteger(Number(seed))
    && concurrency !== '' && Number.isInteger(Number(concurrency))
    && Number(concurrency) >= 1 && Number(concurrency) <= maxConcurrency)

  return (
    <dialog ref={dialog} aria-labelledby="form-title" onCancel={event => {
      event.preventDefault()
      if (!pending) onClose()
    }}>
      <form onSubmit={event => {
        event.preventDefault()
        if (canSubmit && !pending && valid) onSubmit({
          agent_version_id: agentId, scenario_version_ids: [...scenarioIds].sort(), evaluator_version_id: evaluatorId,
          repeats: Number(repeats), seed: Number(seed), concurrency: Number(concurrency),
        })
      }}>
        <h2 id="form-title">Создать прогон</h2>
        {!canSubmit && <p className="notice" role="status">Для запуска опубликуйте в проекте совместимые версии агента, сценария и оценщика.</p>}
        {error && <p className="notice notice-error" role="alert">{error}</p>}
        <label>Версия агента
          <select value={agentId} disabled={pending} onChange={event => {
            const id = event.target.value
            const modality = agents.find(item => item.id === id)?.modality
            setAgent(id)
            setScenarioIds(previous => previous.filter(scenario => scenarios.some(item => item.id === scenario && item.modality === modality)))
          }} required>
            <option value="" disabled>Выберите версию</option>
            {agents.map(item => <option key={item.id} value={item.id}>{item.label}</option>)}
          </select>
        </label>
        <fieldset className="scenario-picker" disabled={pending}>
          <legend>Версии сценариев</legend>
          {compatible.length === 0 && <p>{agent ? 'Нет опубликованных сценариев этого типа.' : 'Сначала выберите версию агента.'}</p>}
          {compatible.map(item => <label key={item.id}>
            <input type="checkbox" checked={scenarioIds.includes(item.id)} onChange={event => {
              const checked = event.target.checked
              setScenarioIds(previous => checked ? [...previous, item.id] : previous.filter(id => id !== item.id))
            }} />
            {item.label}
          </label>)}
        </fieldset>
        <label>Версия оценщика
          <select value={evaluatorId} disabled={pending} onChange={event => setEvaluator(event.target.value)} required>
            <option value="" disabled>Выберите версию</option>
            {evaluators.map(item => <option key={item.id} value={item.id}>{evaluatorLabel(item)}</option>)}
          </select>
        </label>
        <div className="run-settings">
          <label>Повторы<input type="number" min="1" max="10" value={repeats} disabled={pending} required onChange={event => setRepeats(event.target.value)} /></label>
          <label>Seed<input type="number" step="1" min={Number.MIN_SAFE_INTEGER} max={Number.MAX_SAFE_INTEGER}
            value={seed} disabled={pending} required onChange={event => setSeed(event.target.value)} /></label>
          <label>Параллельность<input type="number" min="1" max={maxConcurrency} value={concurrency} disabled={pending} required
            onChange={event => setConcurrency(event.target.value)} /></label>
        </div>
        {count > 200 && <p role="status">Максимум 200 сессий на прогон. Уменьшите число сценариев или повторов.</p>}
        {scenarioIds.length > 100 && <p role="status">Выберите до 100 версий сценариев.</p>}
        <div className="form-actions">
          <button type="button" className="secondary" disabled={pending} onClick={onClose}>Отмена</button>
          <button type="submit" className="primary" disabled={!canSubmit || !valid || pending}>
            {pending ? 'Создаём прогон…' : 'Создать прогон'}
          </button>
        </div>
      </form>
    </dialog>
  )
}
