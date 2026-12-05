import { routes } from './platform.generated'
import type { APIError, Operations, PasswordLoginInput, PasswordRegisterInput, ProjectInput, RunAccepted, RunInput } from './platform.generated'
import type { Catalog } from '../types/poligon'

const prefix = '/api/v1'
const base = import.meta.env.VITE_API_BASE_URL?.trim().replace(/\/+$/, '') || prefix
type Operation = keyof Operations
type Page<T> = { items: T[]; next_cursor: string | null }

export class PlatformError extends Error {
  readonly status: number
  readonly code: string
  readonly requestId?: string

  constructor(status: number, error?: APIError['error']) {
    const authMessages: Record<string, string> = {
      INVALID_CREDENTIALS: 'Неверный логин или пароль.',
      USERNAME_UNAVAILABLE: 'Этот логин уже занят. Выберите другой или войдите.',
      AUTH_RATE_LIMITED: 'Слишком много попыток. Попробуйте позже.',
    }
    const message = (error && authMessages[error.code]) ?? {
      401: 'Сессия истекла. Войдите снова.',
      403: error?.code === 'CSRF_REJECTED'
        ? 'Platform отклонил запрос. Обновите страницу и повторите действие.'
        : 'Недостаточно прав для этого действия в проекте.',
      409: (error?.message || 'Данные изменились.') + ' Обновите данные и повторите действие.',
      412: 'Данные изменились. Обновите их и повторите действие.',
    }[status] ?? error?.message ?? 'Platform вернул HTTP ' + status + '.'
    super(message)
    this.status = status
    this.code = error?.code ?? ''
    this.requestId = error?.request_id
  }
}

export function messageOf(error: unknown) {
  if (error instanceof PlatformError && error.requestId) return error.message + ' ID запроса: ' + error.requestId
  return error instanceof Error ? error.message : 'Неизвестная ошибка.'
}

function platformUrl(path: string) {
  if (base !== prefix) throw new Error('Для Platform укажите VITE_API_BASE_URL=/api/v1.')
  return base + path.slice(prefix.length)
}

export function createPlatformApi(onUnauthorized?: () => void) {
  async function request<K extends Operation>(
    operation: K,
    options: {
      path: Operations[K]['path']
      query?: Record<string, string>
      body?: Operations[K]['request']
      csrf?: string
      idempotencyKey?: string
      signal?: AbortSignal
    },
  ): Promise<Operations[K]['response']> {
    const spec = routes[operation]
    const path = spec.path.replace(/\{([^}]+)\}/g, (_, key: string) =>
      encodeURIComponent(String((options.path as Record<string, string>)[key])))
    const query = options.query ? '?' + new URLSearchParams(options.query) : ''
    const url = platformUrl(path) + query
    const timeout = AbortSignal.timeout(15_000)
    const signal = options.signal ? AbortSignal.any([options.signal, timeout]) : timeout
    const headers: Record<string, string> = { Accept: 'application/json' }
    if (options.body !== undefined) headers['Content-Type'] = 'application/json'
    if (options.csrf) headers['X-CSRF-Token'] = options.csrf
    if (options.idempotencyKey) headers['Idempotency-Key'] = options.idempotencyKey

    try {
      const response = await fetch(url, {
        method: spec.method, credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal, headers,
        body: options.body === undefined ? undefined : JSON.stringify(options.body),
      })
      if (!response.ok) {
        const passwordAuth = operation === 'loginWithPassword' || operation === 'registerWithPassword'
        if (response.status === 401 && !passwordAuth && !signal.aborted) onUnauthorized?.()
        if (response.status === 404 && passwordAuth) {
          throw new Error('Вход по паролю недоступен. Проверьте, что Platform запущен с AUTH_MODE=password.')
        }
        const body = await response.json().catch(() => undefined) as APIError | undefined
        throw new PlatformError(response.status, body?.error)
      }
      if (!response.headers.get('content-type')?.includes('application/json')) {
        throw new Error('Вместо JSON Platform вернул другой ответ. Проверьте прокси и путь /api/v1.')
      }
      return await response.json() as Operations[K]['response']
    } catch (error) {
      if (options.signal?.aborted || error instanceof PlatformError) throw error
      if (timeout.aborted) throw new Error('Platform слишком долго отвечает.')
      if (error instanceof TypeError) throw new Error('Нет связи с Platform. Проверьте подключение и прокси.')
      throw error
    }
  }

  return {
    login: (body: PasswordLoginInput) => request('loginWithPassword', { path: {}, body }),
    register: (body: PasswordRegisterInput) => request('registerWithPassword', { path: {}, body }),
    profile: (signal: AbortSignal) => request('getProfile', { path: {}, signal }),
    logout: (csrf: string) => request('logout', { path: {}, csrf }),
    projects: (signal: AbortSignal) => allPages(query => request('listProjects', { path: {}, query, signal })),
    createProject: (body: ProjectInput, csrf: string) => request('createProject', { path: {}, body, csrf }),
    catalog: async (projectId: string, signal: AbortSignal): Promise<Catalog> => {
      const path = { project_id: projectId }
      const [agents, scenarios, evaluators] = await Promise.all([
        allPages(query => request('listAgents', { path, query, signal })),
        allPages(query => request('listScenarios', { path, query, signal })),
        allPages(query => request('listEvaluatorVersions', { path, query, signal })),
      ])
      const [agentResources, scenarioResources] = await Promise.all([
        mapInBatches(agents, async resource => ({
          ...resource,
          versions: await allPages(query => request('listAgentVersions', {
            path: { ...path, resource_id: resource.id }, query, signal,
          })),
        })),
        mapInBatches(scenarios, async resource => ({
          ...resource,
          versions: await allPages(query => request('listScenarioVersions', {
            path: { ...path, resource_id: resource.id }, query, signal,
          })),
        })),
      ])
      return { agents: agentResources, scenarios: scenarioResources, evaluators }
    },
    runs: (project_id: string, signal: AbortSignal) => allPages(query =>
      request('listRuns', { path: { project_id }, query, signal })),
    run: (project_id: string, run_id: string, signal: AbortSignal) =>
      request('getRun', { path: { project_id, run_id }, signal }),
    start: (project_id: string, body: RunInput, csrf: string, idempotencyKey: string) =>
      request('createRun', { path: { project_id }, body, csrf, idempotencyKey }).then(accepted),
    retry: (project_id: string, run_id: string, csrf: string, idempotencyKey: string) =>
      request('retryRun', { path: { project_id, run_id }, body: {}, csrf, idempotencyKey }).then(accepted),
    report: (project_id: string, run_id: string, signal: AbortSignal) =>
      request('getReport', { path: { project_id, run_id }, signal }),
    sessions: (project_id: string, run_id: string, signal: AbortSignal) => allPages(query =>
      request('listSessions', { path: { project_id, run_id }, query, signal })),
    events: (project_id: string, session_id: string, attempt: number, signal: AbortSignal) =>
      allPages(query => request('getSessionEvents', {
        path: { project_id, session_id }, query: { ...query, attempt_no: String(attempt) }, signal,
      }), 'after_seq'),
    assessment: (project_id: string, session_id: string, signal: AbortSignal) =>
      request('getAssessment', { path: { project_id, session_id }, signal }),
  }
}

export type PlatformApi = ReturnType<typeof createPlatformApi>

function accepted(result: RunAccepted) {
  if (typeof result?.run_id !== 'string' || !result.run_id) {
    throw new Error('В ответе Platform нет run_id.')
  }
  return result
}

async function allPages<T>(
  load: (query: Record<string, string>) => Promise<Page<T>>,
  cursorKey = 'cursor',
): Promise<T[]> {
  const items: T[] = []
  const seen = new Set<string>()
  let cursor: string | null = null
  do {
    const query: Record<string, string> = { limit: '100' }
    if (cursor) query[cursorKey] = cursor
    const page = await load(query)
    if (!Array.isArray(page.items) || (page.next_cursor !== null && typeof page.next_cursor !== 'string')) {
      throw new Error('Platform вернул некорректную страницу данных.')
    }
    for (const item of page.items) items.push(item)
    cursor = page.next_cursor
    if (cursor && seen.has(cursor)) throw new Error('Platform повторил курсор страницы.')
    if (cursor) seen.add(cursor)
  } while (cursor)
  return items
}

async function mapInBatches<T, R>(items: T[], load: (item: T) => Promise<R>): Promise<R[]> {
  const output: R[] = []
  for (let index = 0; index < items.length; index += 5) {
    output.push(...await Promise.all(items.slice(index, index + 5).map(load)))
  }
  return output
}
