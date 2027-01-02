import { useState, useEffect, useEffectEvent } from 'react'
import { useRead, useAction, useProject, query, go, demo } from './hooks'
import { Actions, Details, Field, Status } from './ui'
import { money, budget } from './client'
import { classify, object, entry } from './report'
import type { Run, Session } from './platform'
import { Job } from './Analysis'

const running=(run:Run)=>['queued','running','cancelling'].includes(run.status)
const states={queued:'В очереди',running:'Выполняется',cancelling:'Останавливается',failed:'Технический сбой',completed:'Завершён',cancelled:'Отменён'}
const verdicts={pass:'Пройдено',fail:'Ошибка агента',inconclusive:'Недостаточно данных'}
function Pages({cursor,more,back}:{cursor:string;more?:string|null;back:(v:string)=>void}){
  return <div className="actions22">{cursor && <button onClick={()=>back('')}>В начало</button>}
    {more && more!==cursor && <button onClick={()=>back(more)}>Следующая страница</button>}</div>
}
export function Runs(){
  const {base,api}=useProject()
  const [cursor,page]=useState('')
  const list=useRead(signal=>api('listRuns',{signal,query:cursor?{cursor,limit:50}:{limit:50}}),cursor)
  const [first,select]=useState(query('baseline'))
  const [second,pick]=useState(query('candidate'))
  return <><h1>История испытаний</h1><Status request={list}/>
    <div className="grid22"><Field label="Исходный прогон" value={first} change={select}/><Field label="Повторный прогон" value={second} change={pick}/></div>
    {first && second && first!==second && <Comparison first={first} second={second}/>}
    {list.data?.items.map(r=><article key={r.id} className="card22">
      <a href={base+'/runs/'+r.id}>{r.id} · {states[r.status]} · {r.verdict?verdicts[r.verdict]:'Нет оценки'}</a>
      <div className="actions22"><button onClick={()=>select(r.id)}>Исходный</button><button onClick={()=>pick(r.id)}>Повторный</button></div>
    </article>)}
    {list.data?.items.length===0 && <a href={base+'/tester'}>Пока нет запусков. Составить план →</a>}
    <Pages cursor={cursor} more={list.data?.next_cursor} back={page}/>
  </>
}
function Comparison({first,second}:{first:string;second:string}){
  const {api,base}=useProject()
  const result=useRead(signal=>api('compareRuns',{query:{baseline_run_id:first,candidate_run_id:second},signal}),first+':'+second)
  return <section className="card22"><h2>Сравнение версий</h2><Status request={result}/>
    {result.data?.items.map((i,n)=><article key={n}>
      <strong className={i.change==='regressed'?'amber':''}>{i.case} · {classify(i.change,i.baseline,i.candidate)}</strong>
      <Difference before={i.baseline} after={i.candidate} change={i.change}/>
      {[i.baseline,i.candidate].map((x,k)=>{
        const id=k?second:first
        const url=base+'/runs/'+encodeURIComponent(id)+((x?.session_id||x?.id)?'?session='+encodeURIComponent(String(x.session_id??x.id))+(x.session_seq?'&seq='+Number(x.session_seq):''):'')
        const usage=object(x?.usage)
        const cost=usage.cost_minor??x?.cost_minor
        return <p key={k}><a href={url}>{k?'Повторный':'Исходный'}</a> · {String(x?.verdict??'Нет данных')} · {String(usage.duration_ms??x?.duration_ms??'—')} мс · {money(typeof cost==='number'?cost:undefined)}</p>
      })}
    </article>)}
  </section>
}

function Difference({before,after,change}:{before:Record<string,unknown>|null;after:Record<string,unknown>|null;change:string}){
  if(!before||!after||classify(change,before,after)==='Несопоставимо')return null
  function delta(key:string){
    const a=object(before?.usage)[key]??before?.[key]
    const b=object(after?.usage)[key]??after?.[key]
    return typeof a==='number' && typeof b==='number'?b-a:undefined
  }
  const time=delta('duration_ms'), cost=delta('cost_minor')
  return <p>Изменение времени · {time==null?'нет данных':(time>0?'+':'')+time+' мс'} · Стоимость · {cost==null?'нет данных':(cost>0?'+':'')+money(cost)}</p>
}

function useUpdates(run:Run|undefined,refresh:()=>void){
  const {project}=useProject()
  const update=useEffectEvent(refresh)
  const [offline,set]=useState(false)
  const id=run && running(run)?run.id:''
  const cursor=run?.last_event_cursor
  useEffect(()=>{
    if(!id)return
    const url='/api/v1/projects/'+encodeURIComponent(project)+'/runs/'+encodeURIComponent(id)+'/stream?after_cursor='+encodeURIComponent(cursor??'')
    let timer:number|undefined
    const queue=()=>{timer??=window.setTimeout(()=>{timer=undefined;update()},350)}
    const source=cursor!=null && typeof EventSource==='function'?new EventSource(url):undefined
    if(source){
      source.onopen=()=>set(false)
      source.onerror=()=>{set(true);queue()}
      source.onmessage=queue
      for(const event of ['stream.reset','run.updated','session.updated','session.progress','assessment.ready','run.completed','run.failed'])source.addEventListener(event,queue)
    }
    const poll=window.setInterval(()=>update(),offline||!source?4000:15000)
    return ()=>{source?.close();clearTimeout(timer);clearInterval(poll)}
  },[project,id,cursor,offline])
  return offline && !!id
}

export function RunPage({id}:{id:string}){
  const {api,base,edit}=useProject()
  const [cursor,page]=useState('')
  const [selected,select]=useState(query('session'))
  const [job,start]=useState('')
  const [cost,set]=useState('0')
  const task=useAction()
  const run=useRead(signal=>api('getRun',{signal,ids:[id]}))
  const r=run.data
  const key=r?r.revision+':'+r.last_event_cursor:''
  const sessions=useRead(signal=>api('listSessions',{signal,ids:[id],query:cursor?{cursor,limit:50}:{limit:50}}),key+':'+cursor)
  const report=useRead(signal=>api('getReport',{signal,ids:[id]}),key)
  const offline=useUpdates(r,run.refresh)
  const chosen=selected||sessions.data?.items[0]?.id
  const baseline=query('baseline')
  return <>
    <h1>Отчёт о прогоне</h1><small>{id}</small><Status request={run}/>
    {offline && <p>Поток прерван. Обновляем через API.</p>}
    {r && <section className="card22">
      <h2>{states[r.status]} · {r.verdict?verdicts[r.verdict]:'Нет оценки'}</h2>
      <p>Версия агента {r.agent_version_id} · {r.session_count} сессий</p>
      <Actions task={task}>
        <button onClick={()=>{run.refresh();report.refresh();sessions.refresh()}}>Обновить</button>
        {edit && running(r) && !r.cancel_requested && <button onClick={()=>task.run(async()=>{await api('cancelRun',{ids:[id]});run.refresh()})}>Отменить</button>}
        {!demo && edit && !running(r) && !query('plan') && <button onClick={()=>confirm('Повторить прогон с прежними условиями?')&&task.run(async()=>go(base+'/runs/'+(await api('retryRun',{ids:[id],body:{}})).run_id))}>Повторить</button>}
      </Actions>
      {query('plan') && <RunPlan id={query('plan')} run={r}/>}
    </section>}
    {baseline && <Comparison first={baseline} second={id}/>}
    <section className="card22"><h2>Итог</h2><Status request={report}/>
      {report.data && <>
        <p>Пройдено · {report.data.pass_rate.denominator?report.data.pass_rate.passed+' из '+report.data.pass_rate.denominator:'нет данных'} · Исключено {report.data.pass_rate.excluded}</p>
        <Details label="Затраты и проверки" value={[report.data.usage,report.data.assertion_counts]}/>
        {report.data.artifact_refs.map((a,i)=><Download key={i} id={a.artifact_id} label={String(a.kind||a.type||'Материал')}/>)}
      </>}
      {edit && r?.status==='completed' && !job && !query('summary') && <>
        <Field label="Лимит расходов на пояснение, ₽" value={cost} change={set} type="number"/>
        <Actions task={task}><button disabled={!cost||Number(cost)<0} onClick={()=>task.run(async()=>start((await api('explainRun',{body:{run_id:id,baseline_run_id:baseline||undefined,limits:budget(Number(cost))}})).job_id))}>Запросить пояснение ИИ</button></Actions>
      </>}
    </section>
    {job && <Job id={job}/>}
    {query('summary') && <Summary id={query('summary')}/>}
    <section className="card22"><h2>Сессии</h2><Status request={sessions}/>
      <label>Сценарий и повтор<select value={chosen||''} onChange={e=>select(e.target.value)}>
        {sessions.data?.items.map(s=><option key={s.id} value={s.id}>{s.dataset_item_id} · {s.repetition_index} · {s.verdict||s.status}</option>)}</select></label>
      <Pages cursor={cursor} more={sessions.data?.next_cursor} back={v=>{page(v);select('')}}/>
    </section>
    {chosen && <SessionView key={chosen} id={chosen} run={id} revision={key+'-'+r?.last_event_cursor}/>}
  </>
}
function RunPlan({id,run}:{id:string;run:Run}){
  const {api,base}=useProject()
  const plan=useRead(signal=>api('readTesterPlan',{signal,ids:[id]}))
  const p=plan.data
  return <><Status request={plan}/>
    {p && p.approval?.agent_version_id===run.agent_version_id && run.status==='completed' && (p.kind==='probe'?
      <a href={base+'/questions?profile_id='+p.profile.id+'&revision='+p.profile.revision+'&probe='+run.id}>Передать наблюдения в профиль</a>:
      <a href={base+'/plans/'+id+'?baseline='+run.id}>Проверить исправление по копии плана</a>)}</>
}
function Download({id,label}:{id:unknown;label:string}){
  const {project}=useProject()
  return typeof id==='string' && /^[a-f0-9-]{36}$/i.test(id)?<a referrerPolicy="no-referrer" href={'/api/v1/projects/'+project+'/artifacts/'+id+'/download'}>{label} ↗</a>:null
}
function Summary({id}:{id:string}){
  const {api}=useProject()
  const summary=useRead(signal=>api('readSummary',{signal,ids:[id]}))
  return <section className="card22"><h2>Объяснение ИИ</h2><Status request={summary}/>
    {summary.data?.limitations.map((l,i)=><p key={i}>{l}</p>)}
    {summary.data?.findings.map((f,i)=><article key={i}>
      <h3>{f.case_key} · {f.requirement} · {f.verdict}</h3>
      <p>Ожидалось · {f.expected}</p><p>Получено · {f.actual}</p>
      <p>{f.recommendation}</p>{f.hypothesis && <p>Техническая гипотеза · {f.hypothesis}</p>}
      {f.evidence.map((e,j)=><Download key={j} id={e.artifact_id} label={e.locator}/>)}
      {!f.evidence.length && <p>Нет доказательств действия</p>}
    </article>)}</section>
}
function SessionView({id,run,revision}:{id:string;run:string;revision:string}){
  const {api}=useProject()
  const s=useRead(signal=>api('getSession',{ids:[id],signal}),revision)
  return <><Status request={s}/>{s.data && s.data.run_id===run && <Log session={s.data} revision={revision}/>}</>
}
function Log({session:s,revision}:{session:Session;revision:string}){
  const {api,edit}=useProject()
  const task=useAction()
  const [attempt,select]=useState(Math.max(1,s.current_attempt_no))
  const [view,tab]=useState('Хронология')
  const [cursor,page]=useState('')
  const [after,jump]=useState(Number(query('seq'))>1?String(Number(query('seq'))-1):'')
  const [evaluation,pick]=useState('')
  const ids=[s.id]
  const events=useRead(signal=>api('getSessionEvents',{ids,signal,query:{limit:100,attempt_no:attempt,...(cursor?{cursor}:after?{after_seq:after}:{})}}),attempt+':'+after+':'+cursor+':'+s.status+revision)
  const scores=useRead(signal=>api('listEvaluations',{signal,ids}),s.status)
  const score=scores.data?.items.find(e=>e.id===(evaluation||s.primary_evaluation_id) && e.attempt_no===attempt)
  const data=score?.assessment
  const assertions=Array.isArray(data?.assertions)?data.assertions.map(object):[]
  const complete=object(data?.completeness).environment===true && data?.simulation_validity==='valid'
  const rows=events.data?.items.map(entry).filter(e=>view==='Хронология'||(view==='Диалог'?e.text.length:e.kind==='tool.request'))
  return <>
    <section className="card22"><h2>Журнал</h2>
      <label>Попытка<select value={attempt} onChange={e=>{select(+e.target.value);page('');jump('');pick('')}}>
        {Array.from({length:Math.max(s.current_attempt_no,1)},(_,i)=><option key={i}>{i+1}</option>)}</select></label>
      <div className="actions22">{['Хронология','Диалог','Вызовы API'].map(x=><button key={x} aria-pressed={x===view} onClick={()=>tab(x)}>{x}</button>)}</div>
      <Status request={events}/>
      {rows?.length===0 && <p>На этой странице нет событий выбранного вида.</p>}
      {rows?.map((e,i)=><article key={e.seq+':'+i}>
        <small>#{e.seq} · {e.isText?(e.kind==='agent.message'?'Агент':'Клиент'):e.kind}</small>
        {e.isText?e.text.length?e.text.map((line,j)=><p key={j}>{line}</p>):<p>Без текста</p>:
          <><b>{String(e.payload.name??'')} {String(object(e.payload.result).http_status??e.payload.http_status??'')}</b><Details label="Данные события" value={e.payload}/></>}
      </article>)}
      <Pages cursor={cursor||after} more={events.data?.next_cursor} back={next=>{jump('');page(next)}}/>
    </section>
    <section className="card22"><h2>Проверки</h2><Status request={scores}/>
      <label>Оценка<select value={score?.id||''} onChange={e=>pick(e.target.value)}><option value="">Выберите оценку</option>
        {scores.data?.items.filter(e=>e.attempt_no===attempt).map(e=><option key={e.id} value={e.id}>{e.id===s.primary_evaluation_id?'Первичная':'Дополнительная'} · {e.status} · {e.id}</option>)}</select></label>
      {!complete && <p className="amber">Эффект в CRM не подтверждён снимком или симуляция не проверена.</p>}
      {assertions.map((a,i)=>{
        const evidence=Array.isArray(a.evidence)?a.evidence.map(object):[]
        const count=a.rule_id==='booking.count.v1' && complete && evidence.some(e=>e.json_pointer==='/orders'&&e.artifact_id)
        return <article key={i}><b>{String(a.rule_id)} · {String(a.status)}</b>
          {count && <p className={a.actual===2?'amber':'mint'}>Заявок в снимке · {String(a.actual)}</p>}
          {a.rule_id!=='booking.count.v1' || count ? <p>{String(a.reason||'')}</p> : <p className="amber">Число заявок не подтверждено снимком CRM.</p>}<Details label="Ожидание и результат" value={{expected:a.expected,actual:a.actual}}/>
          {evidence.map((e,j)=><Download key={j} id={e.artifact_id} label={String(e.json_pointer||'Материал')}/>)}</article>
      })}
      <Actions task={task}>
        <button onClick={scores.refresh}>Обновить оценки</button>
        {!demo && edit && score && <button onClick={()=>confirm('Запросить отдельную оценку?')&&task.run(async()=>{await api('reevaluate',{ids,body:{evaluator_version_id:score.evaluator_version_id}});scores.refresh()})}>Оценить заново</button>}
      </Actions>
    </section>
  </>
}
