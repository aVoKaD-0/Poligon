import { routes, type Operations } from './platform.ts'

type Name = keyof Operations
type Options<K extends Name> = {
  ids?: string[]
  query?: Record<string, string | number>
  revision?: number | string
  body?: Operations[K]['body']
  signal?: AbortSignal
}
const pending = new Map<string, Promise<unknown>>()
const memory = new Map<string, string>()
function retained(scope: string, value?: string) {
  if (value) memory.set(scope, value)
  if (value === '') memory.delete(scope)
  try {
    if (value) sessionStorage.setItem(scope, value)
    if (value === '') sessionStorage.removeItem(scope)
    return sessionStorage.getItem(scope) || memory.get(scope)
  } catch { return memory.get(scope) }
}

export class ApiError extends Error {
  status: number
  constructor(status: number, code = '', request = '') {
    const messages: Record<number, string> = {
      400:'Проверьте заполненные поля.', 401:'Войдите снова или проверьте данные для входа.',
      403:'Недостаточно прав. Обновите сведения о доступе.', 404:'Ресурс недоступен.',
      409:'Конфликт изменений. Сверьте актуальную версию.', 412:'Есть более новая редакция. Сравните изменения.',
      422:'Проверьте данные и ограничения.', 429:'Слишком много запросов. Повторите позже.'
    }
    super((code === 'INCOMPARABLE_RUNS' ? 'Прогоны несопоставимы. Сверьте сценарии, среду, оценщика, повторы и seed.' : code === 'INVALID_CREDENTIALS' ? 'Проверьте логин и пароль.' : code === 'REAUTH_REQUIRED' ? 'Нужен повторный вход. После входа подтвердите действие заново.'
      : messages[status] ?? 'Сервис временно недоступен. Повторите позже.') +
      (code ? ' · ' + code : '') + (request ? ' · ID ' + request : ''))
    this.status = status
  }
}

export function client(user = '', csrf = '', project = '', expired = () => {}) {
  return async function call<K extends Name>(name: K, options: Options<K> = {}): Promise<Operations[K]['result']> {
    const [method, template, fields] = routes[name]
    const needs = (field: string) => (fields as readonly string[]).includes(field)
    const ids = [...(options.ids ?? [])]
    const url = template.replace(/\{(\w+)\}/g, (_, key) => {
      const id = key === 'project_id' ? project : ids.shift()
      if (!id || !/^[\w-]+$/.test(id)) throw Error('Некорректный идентификатор.')
      return encodeURIComponent(id)
    })
    const params = new URLSearchParams()
    for (const [k,v] of Object.entries(options.query ?? {})) params.set(k, String(v))
    const path = url + (params.size ? '?' + params : '')
    const headers: Record<string,string> = {}
    if (needs('X-CSRF-Token')) {
      if (!csrf) throw new ApiError(401)
      headers['X-CSRF-Token'] = csrf
    }
    if (needs('If-Match')) {
      if (!options.revision) throw Error('Нужна актуальная редакция.')
      headers['If-Match'] = JSON.stringify(String(options.revision))
    }
    const body = JSON.stringify(options.body)
    if (body) headers['Content-Type'] = 'application/json'
    async function send() {
      const timeout = AbortSignal.timeout(25000)
      const signal = options.signal ? AbortSignal.any([options.signal, timeout]) : timeout
      try {
        const response = await fetch(path, { method, headers, body, signal, mode:'same-origin',
          credentials:'same-origin', cache:'no-store', redirect:'error', referrerPolicy:'same-origin' })
        if (response.status === 401 && user) expired()
        const data = await response.json().catch(() => undefined)
        if (!response.ok) throw new ApiError(response.status, data?.error?.code, data?.error?.request_id ?? response.headers.get('x-request-id'))
        if (!data) throw Error('Platform вернула неожиданный ответ.')
        return data
      } catch (e) {
        if (timeout.aborted) throw Error('Время ожидания истекло. Проверьте состояние и повторите запрос.')
        if (e instanceof TypeError) throw Error('Нет связи с Platform. Проверьте сеть и повторите.')
        throw e
      }
    }
    if (!needs('Idempotency-Key')) return send()
    // Never persist request bodies or contact details, even as storage keys.
    const bytes = new TextEncoder().encode(JSON.stringify([user, method, path, options.revision, body]))
    const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes))
    const scope = 'poligon22:' + Array.from(digest).join('-')
    const running = pending.get(scope)
    if (running) return running as Promise<Operations[K]['result']>
    const key = retained(scope) || crypto.randomUUID()
    retained(scope, key)
    headers['Idempotency-Key'] = key
    const action = send().then(value => {
      retained(scope, '')
      return value
    }).catch(error => {
      if (error instanceof ApiError && error.status < 500 && ![408,409,429].includes(error.status)) retained(scope, '')
      throw error
    }).finally(() => pending.delete(scope))
    pending.set(scope, action)
    return action
  }
}
export type Api = ReturnType<typeof client>
export const split = (value:string) => value.split('\n').map(x => x.trim()).filter(Boolean)
export const money = (value?:number) => value == null ? 'Нет оценки' : (value/100).toLocaleString('ru-RU') + ' ₽'
export const budget = (rub = 0) => ({ currency:'RUB' as const, max_cost_minor:Math.round(rub*100),
  max_sessions:20, max_calls:20, max_turns:8, deadline_seconds:120 })
export const ref = ({id,revision}:{id:string;revision:number}) => ({id,revision})
