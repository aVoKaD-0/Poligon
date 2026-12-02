import assert from 'node:assert/strict'
import { once } from 'node:events'
import { test } from 'node:test'
import { createDemoServer } from '../demo/server.mjs'

const versions = [
  ['demo-fixed.v1', 'passed'],
  ['demo-buggy.v1', 'defect'],
  ['demo-unavailable.v1', 'error'],
]

async function startDemo(t, options) {
  let time = Date.parse('2026-12-01T12:00:00Z')
  const server = createDemoServer({ ...options, now: () => time })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => new Promise(resolve => server.close(resolve)))
  const root = 'http://127.0.0.1:' + server.address().port
  return {
    advance: milliseconds => { time += milliseconds },
    get: path => fetch(root + path),
    start: config => fetch(root + '/api/runs', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(config),
    }),
  }
}

async function expectError(response, status) {
  assert.equal(response.status, status)
  const { error } = await response.json()
  for (const field of ['code', 'message', 'request_id']) assert.ok(error[field])
  assert.deepEqual(error.details, {})
}

test('demo catalog, seeded history and report payloads follow the contract', async t => {
  const { get } = await startDemo(t)
  const response = await get('/api/catalog')
  assert.equal(response.headers.get('x-poligon-mode'), 'demo')
  const catalog = await response.json()
  assert.equal(catalog.scenarios.length, 8)
  assert.equal(new Set(catalog.scenarios.map(scenario => scenario.id)).size, 8)
  assert.ok(catalog.scenarios.some(scenario => scenario.id === 'timeout-after-save'))
  assert.deepEqual(catalog.agentVersions, versions.map(([agent]) => agent))
  const runs = await get('/api/runs').then(result => result.json())
  assert.deepEqual(runs.map(run => run.id), ['demo-passed', 'demo-defect', 'demo-error'])
  for (const run of runs) {
    const report = await get('/api/runs/' + run.id).then(result => result.json())
    assert.deepEqual(report.run, run)
    assert.equal(typeof report.actual, 'string')
    assert.ok(report.events.length)
  }
})

test('all agent versions reach the correct result, with progressive reports', async t => {
  const { get, start, advance } = await startDemo(t)
  const ids = await Promise.all(versions.map(async ([agent]) => {
    const response = await start({ scenarioId: 'timeout-after-save', agent })
    assert.equal(response.status, 202)
    return (await response.json()).id
  }))
  assert.equal(new Set(ids).size, versions.length)
  const reports = () => Promise.all(ids.map(id => get('/api/runs/' + id).then(result => result.json())))

  advance(1999)
  for (const report of await reports()) {
    assert.equal(report.run.status, 'queued')
    assert.equal(report.actual, null)
    assert.equal(report.run.duration, null)
  }
  advance(1)
  for (const report of await reports()) {
    assert.equal(report.run.status, 'running')
    assert.equal(report.events.length, 1)
  }
  advance(5999)
  assert.ok((await reports()).every(report => report.run.status === 'running' && report.actual === null))
  advance(1)

  const finished = await reports()
  for (const [index, report] of finished.entries()) {
    assert.equal(report.run.agent, versions[index][0])
    assert.equal(report.run.status, versions[index][1])
    assert.equal(report.run.duration, 8)
    assert.ok(report.actual)
    assert.ok(report.events.some(event => event.source === 'Стенд'))
  }
  assert.equal(finished[1].events.filter(event => event.operation === 'create_appointment').length, 2)
  assert.equal(finished[2].events.filter(event => event.source === 'API').length, 0)
  const history = await get('/api/runs').then(result => result.json())
  assert.equal(history.length, 6)
  assert.deepEqual(history.find(run => run.id === ids[0]), finished[0].run)
})

test('invalid input, a missing report and unsupported demo routes return structured errors', async t => {
  const { get, start } = await startDemo(t)
  await expectError(await get('/api/runs/does-not-exist'), 404)
  await expectError(await start({ scenarioId: 'does-not-exist', agent: 'demo-fixed.v1' }), 400)
  await expectError(await start({ scenarioId: 'timeout-after-save', agent: 'unknown' }), 400)
  await expectError(await get('/api/runs/demo-passed/cancel'), 404)
  const history = await get('/api/runs').then(result => result.json())
  assert.equal(history.length, 3)
})

test('the 500-record limit returns 429 and a fresh server restores the seed history', async t => {
  const { get, start } = await startDemo(t)
  const config = { scenarioId: 'timeout-after-save', agent: 'demo-fixed.v1' }
  for (let count = 3; count < 500; count++) {
    const result = await start(config)
    assert.equal(result.status, 202)
    await result.json()
  }
  await expectError(await start(config), 429)
  assert.equal((await get('/api/runs').then(result => result.json())).length, 500)
  const fresh = await startDemo(t)
  assert.equal((await fresh.get('/api/runs').then(result => result.json())).length, 3)
})
