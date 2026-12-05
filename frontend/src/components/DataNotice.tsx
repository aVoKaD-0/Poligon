import type { LoadState } from '../api/useLoad'

export function DataNotice({ resource, label }: { resource: LoadState<unknown>; label: string }) {
  if (resource.error) return <p className="notice notice-error" role="alert">{label}. {resource.error}</p>
  if (resource.loading && resource.data === undefined) return <p className="notice" role="status">Загрузка данных…</p>
  return null
}
