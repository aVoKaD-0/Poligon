import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { createServer } from 'vite'

let vite
let createPlatformApi
let PlatformError
let idempotentAction

before(async () => {
  vite = await createServer({
    configFile: false, envDir: false, cacheDir: 'node_modules/.vite-platform-tests',
    server: { middlewareMode: true, ws: false },
  })
  const api = await vite.ssrLoadModule('/src/api/poligon.ts')
  const keys = await vite.ssrLoadModule('/src/api/idempotency.ts')
  createPlatformApi = api.createPlatformApi
  PlatformError = api.PlatformError
  idempotentAction = keys.idempotentAction
})
after(async () => { await vite?.close() })

const json = (body, status = 200) => Response.json(body, { status })
const signal = () => new AbortController().signal
const errorBody = (code, message) => ({ error: { code, message, request_id: 'request-1', details: {} } })

test('profile and logout stay same-origin, use the fixed prefix and handle a missing session', async t => {
  let expired = 0
  const responses = [
    json(errorBody('UNAUTHENTICATED', 'Login required'), 401),
    json({ id: 'user', name: 'User', csrf_token: 'csrf-from-me', session_expires_at: '', project_roles: [] }),
    json({ ok: true }),
  ]
  const fetch = t.mock.method(globalThis, 'fetch', async () => responses.shift())
  const api = createPlatformApi(() => expired++)
  await assert.rejects(api.profile(signal()), error => error instanceof PlatformError && error.status === 401)
  const me = await api.profile(signal())
  await api.logout(me.csrf_token)
  const [logoutUrl, logout] = fetch.mock.calls[2].arguments
  assert.deepEqual(fetch.mock.calls.slice(0, 2).map(call => call.arguments[0]), ['/api/v1/me', '/api/v1/me'])
  assert.equal(expired, 1)
  assert.equal(logoutUrl, '/api/v1/auth/logout')
  assert.equal(logout.method, 'POST')
  assert.equal(logout.headers['X-CSRF-Token'], 'csrf-from-me')
  assert.ok(fetch.mock.calls.every(call => call.arguments[1].credentials === 'same-origin'))
  assert.ok(fetch.mock.calls.slice(0, 2).every(call => !('X-CSRF-Token' in call.arguments[1].headers)))
})

test('password registration opens a session and a failed login does not report session expiry', async t => {
  const credentials = { username: 'test-user', password: 'a test passphrase' }
  const responses = [
    json({ id: 'user', name: 'Тест' }, 201),
    json({ id: 'user', name: 'Тест', csrf_token: 'csrf-from-me', project_roles: [] }),
    json(errorBody('INVALID_CREDENTIALS', 'Incorrect credentials'), 401),
    json(errorBody('USERNAME_UNAVAILABLE', 'Login already taken'), 409),
  ]
  const fetch = t.mock.method(globalThis, 'fetch', async () => responses.shift())
  let expired = 0
  const api = createPlatformApi(() => expired++)
  await api.register({ ...credentials, name: 'Тест' })
  assert.equal((await api.profile(signal())).csrf_token, 'csrf-from-me')
  await assert.rejects(api.login(credentials), /Неверный логин или пароль/)
  await assert.rejects(api.register(credentials), /логин уже занят/)
  assert.equal(expired, 0)
  assert.deepEqual(fetch.mock.calls.map(call => call.arguments[0]), [
    '/api/v1/auth/register', '/api/v1/me', '/api/v1/auth/login', '/api/v1/auth/register',
  ])
  for (const [index, body] of [[0, { ...credentials, name: 'Тест' }], [2, credentials], [3, credentials]]) {
    const request = fetch.mock.calls[index].arguments[1]
    assert.equal(request.method, 'POST')
    assert.equal(request.credentials, 'same-origin')
    assert.equal(request.headers['Content-Type'], 'application/json')
    assert.equal(request.headers['X-CSRF-Token'], undefined)
    assert.deepEqual(JSON.parse(request.body), body)
  }
})

test('creating a first project submits its name with the session CSRF token', async t => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => json({ id: 'new-project', name: 'Проверка' }, 201))
  const result = await createPlatformApi().createProject({ name: 'Проверка' }, 'csrf')
  const [url, options] = fetch.mock.calls[0].arguments
  assert.equal(result.id, 'new-project')
  assert.equal(url, '/api/v1/projects')
  assert.equal(options.method, 'POST')
  assert.equal(options.credentials, 'same-origin')
  assert.equal(options.headers['X-CSRF-Token'], 'csrf')
  assert.deepEqual(JSON.parse(options.body), { name: 'Проверка' })
})

test('resources and session events keep their project scope and follow the proper cursor', async t => {
  const captured = []
  t.mock.method(globalThis, 'fetch', async path => {
    const url = new URL(path, 'http://localhost')
    captured.push(url)
    if (url.pathname.endsWith('/projects')) return url.searchParams.has('cursor')
      ? json({ items: [{ id: 'p2' }], next_cursor: null })
      : json({ items: [{ id: 'p1' }], next_cursor: 'cursor/2' })
    if (url.pathname.endsWith('/events')) return url.searchParams.has('after_seq')
      ? json({ items: [{ session_seq: '101' }], next_cursor: null })
      : json({ items: [{ session_seq: '100' }], next_cursor: '100' })
    return json({ items: [], next_cursor: null })
  })
  const api = createPlatformApi()
  assert.deepEqual((await api.projects(signal())).map(project => project.id), ['p1', 'p2'])
  assert.deepEqual((await api.events('p1', 's1', 2, signal())).map(row => row.session_seq), ['100', '101'])
  await api.runs('p2', signal())
  assert.equal(captured[1].searchParams.get('cursor'), 'cursor/2')
  assert.equal(captured[2].pathname, '/api/v1/projects/p1/sessions/s1/events')
  assert.equal(captured[3].searchParams.get('after_seq'), '100')
  assert.equal(captured[3].searchParams.get('attempt_no'), '2')
  assert.equal(captured[4].pathname, '/api/v1/projects/p2/runs')
})

test('an uncertain submission reuses its key and a new submission gets a new key', async t => {
  const keys = []
  const input = {
    agent_version_id: 'agent', scenario_version_ids: ['scenario'], evaluator_version_id: 'evaluator',
    repeats: 2, seed: 42, concurrency: 1,
  }
  t.mock.method(globalThis, 'fetch', async (path, request) => {
    assert.equal(path, '/api/v1/projects/p1/runs')
    assert.deepEqual(JSON.parse(request.body), input)
    assert.equal(request.headers['X-CSRF-Token'], 'csrf')
    assert.equal(request.headers['If-Match'], undefined)
    keys.push(request.headers['Idempotency-Key'])
    return keys.length === 1 ? json(errorBody('DEPENDENCY_UNAVAILABLE', 'Unavailable'), 503)
      : json({ run_id: 'run-1' }, 202)
  })
  const api = createPlatformApi()
  const send = key => api.start('p1', input, 'csrf', key)
  await assert.rejects(idempotentAction('test:p1:create', send), /тот же ключ/)
  assert.equal((await idempotentAction('test:p1:create', send)).run_id, 'run-1')
  await idempotentAction('test:p1:create', send)
  assert.ok(keys[0])
  assert.equal(keys[0], keys[1])
  assert.notEqual(keys[1], keys[2])
})

test('a finished run uses separate detail, report and assessment endpoints', async t => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => json({}))
  const api = createPlatformApi()
  await api.run('p1', 'r1', signal())
  await api.report('p1', 'r1', signal())
  await api.assessment('p1', 's1', signal())
  assert.deepEqual(fetch.mock.calls.map(call => call.arguments[0]), [
    '/api/v1/projects/p1/runs/r1', '/api/v1/projects/p1/runs/r1/report', '/api/v1/projects/p1/sessions/s1/assessment',
  ])
})

test('retry uses its own operation and a conflict asks to refresh', async t => {
  const request = t.mock.method(globalThis, 'fetch', async () => json(errorBody('CONFLICT', 'Прогон ещё активен.'), 409))
  const api = createPlatformApi()
  await assert.rejects(api.retry('project', 'run', 'csrf-token', 'retry-key'), /Обновите данные/)
  const [url, options] = request.mock.calls[0].arguments
  assert.equal(url, '/api/v1/projects/project/runs/run/retry')
  assert.equal(options.body, '{}')
  assert.equal(options.headers['X-CSRF-Token'], 'csrf-token')
  assert.equal(options.headers['Idempotency-Key'], 'retry-key')
  assert.equal(options.headers['If-Match'], undefined)
})

test('the same submission stays locked if the project view is opened again while it is in flight', async () => {
  let sends = 0
  let finish
  const send = async () => {
    sends++
    return new Promise(resolve => { finish = resolve })
  }
  const first = idempotentAction('test:p1:pending', send)
  const second = idempotentAction('test:p1:pending', send)
  assert.equal(first, second)
  assert.equal(sends, 1)
  finish({ run_id: 'accepted' })
  assert.deepEqual(await second, { run_id: 'accepted' })
})
