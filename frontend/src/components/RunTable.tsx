import type { Run as PlatformRun, Session } from '../api/platform.generated'
import { statusLabels, verdictLabels } from '../data/statusLabels'
import type { RunSummary } from '../types/poligon'

const dateFormat = new Intl.DateTimeFormat('ru-RU', {
  day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit',
})

export function Status({ status }: { status: PlatformRun['status'] | Session['status'] }) {
  return <span className={'status ' + status}>{statusLabels[status]}</span>
}

export function Verdict({ verdict }: { verdict: PlatformRun['verdict'] }) {
  return verdict ? <span className={'status ' + verdict}>{verdictLabels[verdict]}</span> : <span>—</span>
}

export function RunTable({ runs, emptyMessage = 'Прогонов пока нет.' }: { runs: RunSummary[]; emptyMessage?: string }) {
  if (!runs.length) return <p className="empty panel" role="status">{emptyMessage}</p>

  return (
    <div className="table-panel">
      <table role="table" aria-label="Прогоны">
        <thead role="rowgroup"><tr role="row">
          <th role="columnheader" scope="col">Прогон</th><th role="columnheader" scope="col">Сценарий</th><th role="columnheader" scope="col">Версия агента</th>
          <th role="columnheader" scope="col">Статус</th><th role="columnheader" scope="col">Вердикт</th><th role="columnheader" scope="col">Запуск</th><th role="columnheader" scope="col">Время</th>
        </tr></thead>
        <tbody role="rowgroup">{runs.map(run => (
          <tr role="row" key={run.id}>
            <td role="cell" data-label="Прогон"><a className="mono" href={'#run/' + encodeURIComponent(run.id)}>#{run.id}</a></td>
            <td role="cell" data-label="Сценарий">{run.scenarioName}</td>
            <td role="cell" data-label="Версия агента"><code>{run.agent}</code></td>
            <td role="cell" data-label="Статус"><Status status={run.status} /></td>
            <td role="cell" data-label="Вердикт"><Verdict verdict={run.verdict} /></td>
            <td role="cell" data-label="Запуск"><time dateTime={run.created_at}>{dateFormat.format(new Date(run.created_at))}</time></td>
            <td role="cell" data-label="Время"><span className="mono">{run.duration === null ? '—' : run.duration + ' с'}</span></td>
          </tr>
        ))}</tbody>
      </table>
    </div>
  )
}
