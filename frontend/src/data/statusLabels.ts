import type { Run, Session } from '../api/platform.generated'

export const statusLabels: Record<Run['status'] | Session['status'], string> = {
  queued: 'В очереди',
  running: 'Выполняется',
  evaluating: 'Оценивается',
  cancelling: 'Отменяется',
  completed: 'Завершён',
  cancelled: 'Отменён',
  failed: 'Сбой выполнения',
}
export const verdictLabels = {
  pass: 'Успешно',
  fail: 'Дефект',
  inconclusive: 'Недостаточно данных',
} as const

export function isActive(status: Run['status']) {
  return status === 'queued' || status === 'running' || status === 'cancelling'
}
