import type { Catalog, Run, RunConfig, RunReport } from '../types/poligon'

const baseUrl = import.meta.env.VITE_API_BASE_URL?.trim().replace(/\/+$/, '') || '/api'

class ApiError extends Error {
  readonly status: number

  constructor(status: number, message?: string) {
    super(message || 'API вернул ошибку HTTP ' + status + '.')
    this.status = status
  }
}

async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const timeout = AbortSignal.timeout(10_000)
  const signal = options?.signal ? AbortSignal.any([options.signal, timeout]) : timeout
  let response: Response
  try {
    response = await fetch(baseUrl + path, { ...options, credentials: 'omit', cache: 'no-store', signal })
  } catch (error) {
    if (options?.signal?.aborted) throw error
    throw new Error(timeout.aborted
      ? 'Сервер слишком долго отвечает.'
      : 'Нет связи с демо-сервером. Проверьте, запущен ли он.')
  }
  if (!response.ok) {
    const body = await response.json().catch(() => null) as { error?: { message?: string } } | null
    throw new ApiError(response.status, body?.error?.message)
  }
  if (!response.headers.get('content-type')?.includes('application/json')) {
    throw new Error('Вместо JSON сервер вернул другой ответ. Проверьте адрес демо API.')
  }
  return response.json() as Promise<T>
}

export const poligonApi = {
  catalog: (signal: AbortSignal) => request<Catalog>('/catalog', { signal }),
  runs: (signal: AbortSignal) => request<Run[]>('/runs', { signal }),
  async report(id: string, signal: AbortSignal): Promise<RunReport | null> {
    try {
      return await request<RunReport>('/runs/' + encodeURIComponent(id), { signal })
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) return null
      throw error
    }
  },
  async start(config: RunConfig) {
    try {
      return await request<{ id: string }>('/runs', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(config),
      })
    } catch (error) {
      if (error instanceof ApiError && error.status < 500) throw error
      const message = error instanceof Error ? error.message + ' ' : ''
      throw new Error(message + 'Перед новой попыткой проверьте историю: сервер мог принять прогон.')
    }
  },
}
