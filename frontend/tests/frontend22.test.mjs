import {test} from 'node:test'
import assert from 'node:assert/strict'
import {client,ApiError} from '../src/v22/client.ts'
import {entry,lines,classify} from '../src/v22/report.ts'
import {verify,isolatedEndpoint} from '../src/v22/policy.ts'
import definition from '../src/v22/booking.json' with {type:'json'}

const api=client('engineer','csrf','demo')
const options={ids:['plan-1'],revision:4,body:{seed:1,agent_version_id:'v1',repeats:1,concurrency:1}}
const ok=()=>Response.json({run_id:'r1'})
test('one pending launch, reuse after a lost response, fresh key for a new run',async t=>{
  const keys=[]
  let release
  const gate=new Promise(resolve=>{release=resolve})
  t.mock.method(globalThis,'fetch',async(path,init)=>{
    assert.equal(path,'/api/v1/projects/demo/tester/plans/plan-1/runs')
    assert.equal(init.headers['X-CSRF-Token'],'csrf')
    assert.equal(init.headers['If-Match'],'"4"')
    keys.push(init.headers['Idempotency-Key'])
    if(keys.length===1){await gate;throw TypeError('network')}
    return ok()
  })
  const pair=Promise.allSettled([api('executePlan',options),api('executePlan',options)])
  await new Promise(resolve=>setTimeout(resolve,35))
  release()
  assert.deepEqual((await pair).map(r=>r.status),['rejected','rejected'])
  assert.equal(keys.length,1)
  await api('executePlan',options)
  await api('executePlan',options)
  assert.ok(keys[0])
  assert.equal(keys[0],keys[1])
  assert.notEqual(keys[2],keys[0])
})
test('no mutation without CSRF, revision or valid path',async t=>{
  const fetch=t.mock.method(globalThis,'fetch',ok)
  await assert.rejects(client('','','demo')('executePlan',options),ApiError)
  await assert.rejects(api('executePlan',{...options,revision:0}),/редакция/)
  await assert.rejects(api('readBrief',{ids:['../b']}),/идентификатор/)
  assert.equal(fetch.mock.callCount(),0)
})
test('stale revision, role loss and expired login produce separate failures',async t=>{
  let expired=0
  const call=client('u','csrf','demo',()=>expired++)
  let status
  t.mock.method(globalThis,'fetch',async()=>Response.json({error:{request_id:'req-test'}},{status}))
  for(status of [412,403,401]){
    await assert.rejects(call('executePlan',options),e=>e.status===status && e.message.includes('req-test'))
  }
  assert.equal(expired,1)
})
test('legacy text, mixed replies and empty messages preserve the original event sequence',()=>{
  assert.deepEqual(lines({text:'  Текст  '}),['Текст'])
  assert.deepEqual(lines({messages:['Первый',' ',null,{text:'Второй'}],tool_calls:[{}]}),['Первый','Второй'])
  for(const messages of [null,[]]){
    const e=entry({payload:{event_kind:'agent.message',session_seq:2,payload:{messages}}})
    assert.equal(e.seq,'2')
    assert.deepEqual(e.text,[])
  }
  assert.deepEqual(entry({event_kind:'tool.request',payload:{text:'Не реплика'}}).text,[])
})
test('only comparable outcomes count as a fix',()=>{
  const a={verdict:'fail',seed:7}, b={verdict:'pass',seed:7}
  assert.equal(classify('improved',a,b),'Исправлено')
  assert.equal(classify('regressed',b,a),'Ухудшение')
  assert.equal(classify('unchanged',a,a),'Ошибка осталась')
  assert.equal(classify('missing',null,b),'Новый случай')
  for(const other of [{...b,seed:4},{verdict:'inconclusive'},{}])assert.equal(classify('improved',a,other),'Несопоставимо')
  assert.equal(classify('excluded',a,b),'Несопоставимо')
})
const plan={kind:'test',capabilities:{tools:['create_order','list_orders'],rules:['booking.count.v1'],faults:['timeout_after_save'],evidence:['environment_snapshot']}}
const c={key:'C1',state:'ready',priority:'critical',definition,tools:['create_order'],evidence:['environment_snapshot']}
const content={cases:[c],estimate_minor:10,limits:{max_cost_minor:20,max_sessions:2},uncovered:[]}
test('block unknown rules, faults, missing evidence, unsupported actions and destructive probes',()=>{
  assert.deepEqual(verify(plan,content,1).errors,[])
  for(const key of ['tools','rules','faults','evidence']){
    assert.ok(verify({...plan,capabilities:{...plan.capabilities,[key]:[]}},content,1).errors.length)
  }
  assert.match(verify({...plan,kind:'probe'},content,1).errors.join(),/только чтение/)
})
test('budgets, repeat limits, excluded critical cases and missing estimates block approval',()=>{
  assert.equal(verify(plan,content,2).cost,20)
  for(const count of [3,0,1.5,11])assert.ok(verify(plan,content,count).errors.length)
  assert.ok(verify(plan,{...content,estimate_minor:undefined},1).errors.length)
  const blocked=verify(plan,{...content,cases:[c,{...c,key:'C2',state:'excluded'}]},1)
  assert.deepEqual(blocked.gaps,['C2'])
  assert.match(blocked.errors.join(),/Критическая/)
})
test('agent endpoint accepts HTTPS without embedded credentials or query values',()=>{
  assert.ok(isolatedEndpoint('https://sandbox.example.org/agent'))
  for(const url of ['http://example.org','https://foo@example.org','https://example.org/?key=x','javascript:void(0)'])assert.ok(!isolatedEndpoint(url))
})
