import { statusLabels } from '../data/statusLabels'
import type { Run, RunStatus } from '../types/poligon'

const dateFormat = new Intl.DateTimeFormat('ru-RU', {
  day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit',
})

export function Status({ status }: { status: RunStatus }) {
  return <span className={'status ' + status}>{statusLabels[status]}</span>
}

export function RunTable({ runs, emptyMessage = 'Прогонов пока нет.' }: { runs: Run[]; emptyMessage?: string }) {
  if (!runs.length) return <p className="empty panel" role="status">{emptyMessage}</p>

  return (
    <div className="table-panel">
      <table role="table" aria-label="Прогоны">
        <thead role="rowgroup"><tr role="row">
          <th role="columnheader" scope="col">Прогон</th><th role="columnheader" scope="col">Сценарий</th><th role="columnheader" scope="col">Версия агента</th>
          <th role="columnheader" scope="col">Результат</th><th role="columnheader" scope="col">Запуск</th><th role="columnheader" scope="col">Время</th>
        </tr></thead>
        <tbody role="rowgroup">{runs.map(run => (
          <tr role="row" key={run.id}>
            <td role="cell" data-label="Прогон"><a className="mono" href={'#run/' + encodeURIComponent(run.id)}>#{run.id}</a></td>
            <td role="cell" data-label="Сценарий">{run.scenarioName}</td>
            <td role="cell" data-label="Версия агента"><code>{run.agent}</code></td>
            <td role="cell" data-label="Результат"><Status status={run.status} /></td>
            <td role="cell" data-label="Запуск"><time dateTime={run.startedAt}>{dateFormat.format(new Date(run.startedAt))}</time></td>
            <td role="cell" data-label="Время"><span className="mono">{run.duration === null ? '—' : run.duration + ' с'}</span></td>
          </tr>
        ))}</tbody>
      </table>
    </div>
  )
}
