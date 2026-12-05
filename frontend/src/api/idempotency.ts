import { PlatformError } from './poligon'

const prefix = 'poligon-platform:pending:'
const cached = new Map<string, string>()
const inFlight = new Map<string, Promise<unknown>>()

function read(scope: string) {
  try {
    return sessionStorage.getItem(prefix + scope) ?? cached.get(scope)
  } catch {
    return cached.get(scope)
  }
}

function write(scope: string, key?: string) {
  if (key) cached.set(scope, key)
  else cached.delete(scope)
  try {
    if (key) sessionStorage.setItem(prefix + scope, key)
    else sessionStorage.removeItem(prefix + scope)
  } catch {
    // In-memory keys still cover retries in this page when storage is disabled.
  }
}

export function idempotentAction<T>(scope: string, send: (key: string) => Promise<T>): Promise<T> {
  const running = inFlight.get(scope)
  if (running) return running as Promise<T>
  const request = submit(scope, send).finally(() => inFlight.delete(scope))
  inFlight.set(scope, request)
  return request
}

async function submit<T>(scope: string, send: (key: string) => Promise<T>) {
  const retained = read(scope)
  const key = retained ?? crypto.randomUUID()
  write(scope, key)
  try {
    const result = await send(key)
    write(scope)
    return result
  } catch (error) {
    const knownRejection = error instanceof PlatformError && error.status < 500 && error.status !== 408
    if (knownRejection && !retained) write(scope)
    if (!knownRejection) {
      const explanation = error instanceof Error ? error.message + ' ' : ''
      throw new Error(explanation + 'Если повторите отправку, оставьте параметры прежними. Platform получит тот же ключ.')
    }
    throw error
  }
}
