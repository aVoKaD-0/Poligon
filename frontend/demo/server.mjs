import { randomUUID } from 'node:crypto'
import { createReadStream } from 'node:fs'
import { access, stat } from 'node:fs/promises'
import { createServer } from 'node:http'
import { resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { makeEvents, outcomes, scenarios, technicalError } from './scenarios.mjs'

const catalog = {
  scenarios: scenarios.map(({ id, name, description, expected }) => ({ id, name, description, expected })),
  agentVersions: [...outcomes.keys()],
}
const scenariosById = new Map(scenarios.map(scenario => [scenario.id, scenario]))
const allowedOrigins = new Set(['http://localhost:5173', 'http://127.0.0.1:5173'])
const dist = fileURLToPath(new URL('../dist/', import.meta.url))
const assetTypes = {
  js: 'text/javascript; charset=utf-8',
  css: 'text/css; charset=utf-8',
  png: 'image/png',
}

function json(response, status, data) {
  response.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' })
  response.end(JSON.stringify(data))
}

function apiError(response, status, code, message) {
  json(response, status, { error: { code, message, request_id: randomUUID(), details: {} } })
}

function snapshot(record, now) {
  const { id, scenarioId, agent, startedAt } = record
  const scenario = scenariosById.get(scenarioId)
  const elapsed = Math.max(0, (now - startedAt) / 1000)
  const status = elapsed < 2 ? 'queued' : elapsed < 8 ? 'running' : outcomes.get(agent)
  const run = {
    id, scenarioId, agent, scenarioName: scenario.name, startedAt: new Date(startedAt).toISOString(),
    duration: elapsed < 8 ? null : 8, status,
  }
  return { run, scenario, elapsed }
}

async function serveFile(response, path, head) {
  const asset = /^\/assets\/([\w-]+\.(js|css|png))$/.exec(path)
  if (path !== '/' && !asset) return false
  const file = resolve(dist, asset ? 'assets/' + asset[1] : 'index.html')
  const info = await stat(file).catch(() => null)
  if (!info?.isFile()) return false
  response.writeHead(200, {
    'Content-Type': asset ? assetTypes[asset[2]] : 'text/html; charset=utf-8',
    'Content-Length': info.size,
  })
  if (head) response.end()
  else createReadStream(file).on('error', () => response.destroy()).pipe(response)
  return true
}

export function createDemoServer({ now = Date.now, serveSite = false } = {}) {
  const epoch = now()
  const records = new Map([
    { id: 'demo-error', scenarioId: 'reschedule-appointment', agent: 'demo-unavailable.v1', startedAt: epoch - 3_600_000 },
    { id: 'demo-defect', scenarioId: 'timeout-after-save', agent: 'demo-buggy.v1', startedAt: epoch - 2_400_000 },
    { id: 'demo-passed', scenarioId: 'timeout-after-save', agent: 'demo-fixed.v1', startedAt: epoch - 1_200_000 },
  ].map(record => [record.id, record]))

  return createServer(async (request, response) => {
    const path = new URL('http://localhost' + (request.url?.startsWith('/') ? request.url : '/')).pathname
    const method = request.method
    if (!path.startsWith('/api/')) {
      if (serveSite && (method === 'GET' || method === 'HEAD') && await serveFile(response, path, method === 'HEAD')) return
      apiError(response, 404, 'not_found', 'Запрошенный ресурс не найден.')
      return
    }

    response.setHeader('X-Poligon-Mode', 'demo')
    response.setHeader('Cache-Control', 'no-store')
    response.setHeader('Vary', 'Origin')
    if (allowedOrigins.has(request.headers.origin)) {
      response.setHeader('Access-Control-Allow-Origin', request.headers.origin)
      response.setHeader('Access-Control-Allow-Methods', 'GET, POST, OPTIONS')
      response.setHeader('Access-Control-Allow-Headers', 'Content-Type')
    }

    const runMatch = /^\/api\/runs\/([^/]+)$/.exec(path)
    if (path !== '/api/catalog' && path !== '/api/runs' && !runMatch) {
      apiError(response, 404, 'not_found', 'Маршрут демо API не найден.')
      return
    }
    if (method === 'OPTIONS') {
      response.writeHead(204).end()
      return
    }
    if (method === 'GET' && path === '/api/catalog') {
      json(response, 200, catalog)
      return
    }
    if (method === 'GET' && path === '/api/runs') {
      const currentTime = now()
      const recent = [...records.values()].reverse().sort((a, b) => b.startedAt - a.startedAt)
      json(response, 200, recent.map(record => snapshot(record, currentTime).run))
      return
    }
    if (method === 'GET' && runMatch) {
      let record
      try {
        record = records.get(decodeURIComponent(runMatch[1]))
      } catch {
        apiError(response, 400, 'invalid_id', 'Некорректный идентификатор прогона.')
        return
      }
      if (!record) {
        apiError(response, 404, 'run_not_found', 'Прогон не найден.')
        return
      }
      const { run, scenario, elapsed } = snapshot(record, now())
      const outcome = outcomes.get(record.agent)
      const actual = elapsed < 8 ? null : outcome === 'error' ? technicalError : scenario[outcome]
      const events = makeEvents(scenario, outcome).filter(event => Number(event.time.slice(3)) <= elapsed)
      json(response, 200, { run, expected: scenario.expected, actual, events })
      return
    }
    if (method === 'POST' && path === '/api/runs') {
      let config
      try {
        if (!request.headers['content-type']?.toLowerCase().startsWith('application/json')) {
          request.resume()
          apiError(response, 415, 'content_type', 'Отправьте параметры запуска в JSON.')
          return
        }
        let body = ''
        request.setEncoding('utf8')
        for await (const chunk of request.iterator({ destroyOnReturn: false })) {
          body += chunk
          if (body.length > 8192) {
            request.resume()
            apiError(response, 413, 'body_too_large', 'Запрос запуска слишком большой.')
            return
          }
        }
        config = JSON.parse(body)
      } catch {
        apiError(response, 400, 'invalid_json', 'Некорректный JSON запроса.')
        return
      }
      if (!scenariosById.has(config?.scenarioId) || !outcomes.has(config?.agent)) {
        apiError(response, 400, 'invalid_run_config', 'Выберите сценарий и версию агента из каталога.')
        return
      }
      if (records.size >= 500) {
        apiError(response, 429, 'run_limit', 'Достигнут лимит в 500 прогонов. Перезапустите демо-сервер.')
        return
      }
      const id = 'run-' + randomUUID()
      records.set(id, { id, scenarioId: config.scenarioId, agent: config.agent, startedAt: now() })
      json(response, 202, { id })
      return
    }

    response.setHeader('Allow', path === '/api/runs' ? 'GET, POST, OPTIONS' : 'GET, OPTIONS')
    apiError(response, 405, 'method_not_allowed', 'Метод не поддерживается демо API.')
  })
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const serveSite = !process.argv.includes('--api-only')
  const port = Number(process.env.POLIGON_DEMO_PORT ?? 8000)
  if (serveSite) {
    await access(resolve(dist, 'index.html')).catch(() => {
      console.error('Нет собранного сайта. Выполните npm run build или запустите только API через npm run demo.')
      process.exit(1)
    })
  }
  const server = createDemoServer({ serveSite })
  server.on('error', error => {
    console.error(error.code === 'EADDRINUSE'
      ? 'Порт ' + port + ' уже занят. Остановите другой процесс и повторите запуск.'
      : error.message)
    process.exitCode = 1
  })
  server.listen(port, '127.0.0.1', () => {
    const base = 'http://127.0.0.1:' + server.address().port
    console.log(serveSite ? 'ПОЛИГОН · демо: ' + base : 'Демо API: ' + base + '/api')
  })
}
