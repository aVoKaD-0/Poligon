import { useState, useRef } from 'react'
import { useRead, useProject, query, go, useAction } from './hooks'
import { Actions, Field, Status } from './ui'
import { ref,budget,money } from './client'
import type { TesterJob,ProfileRecord } from './platform'

const states={queued:'В очереди',running:'Выполняется',completed:'Готово',cancelled:'Отменено',superseded:'Устарело',failed:'Ошибка'}
const operations={AnalyzeBrief:'Анализ брифа',RefineProfile:'Уточнение требований',ProposeProbes:'Подготовка проб',GeneratePlan:'Составление плана',ValidatePlan:'Проверка плана',ExplainFindings:'Объяснение результатов'}
const active=(j:TesterJob)=>j.state==='queued'||j.state==='running'
export function Job({id}:{id:string}){
  const {api,base,edit}=useProject()
  const count=useRef(0)
  const task=useAction()
  const job=useRead(signal=>api('getTesterJob',{ids:[id],signal}),id,j=>active(j)?(++count.current<4?2000:5000):0)
  const j=job.data
  const out=j?.output
  const params=new URLSearchParams()
  for (const k of ['baseline','plan']) if(query(k))params.set(k,query(k))
  const extra=params.size?'&'+params.toString():''
  const next=out && j && ({
    AnalyzeBrief:'/questions?profile_id='+out.id+'&revision='+out.revision,
    RefineProfile:'/questions?profile_id='+out.id+'&revision='+out.revision,
    GeneratePlan:'/plans/'+out.id,ProposeProbes:'/plans/'+out.id,
    ValidatePlan:'/plans/'+(j.target_id||query('plan'))+'?review='+out.id+extra,
    ExplainFindings:'/runs/'+(j.target_id||query('run'))+'?summary='+out.id+extra
  })[j.operation]
  return <section className="card22"><Status request={job}/>
    {j && <><h2>{operations[j.operation]} · {states[j.state]}</h2><p>Расходы · {money(j.spent_minor)}</p>
      {j.error && <p role="alert">{j.error.message} · {j.error.code}</p>}
      {active(j) && edit && <Actions task={task}><button onClick={()=>task.run(async()=>{await api('cancelTesterJob',{ids:[id]});job.refresh()})}>Отменить задание</button></Actions>}
      {j.state==='completed' && next && <a className="primary" href={base+next}>Открыть результат</a>}
      {j.state==='failed' && j.operation==='AnalyzeBrief' && j.target_id && <a href={base+'/brief?id='+j.target_id}>Вернуться к брифу и повторить</a>}</>}
  </section>
}

export function Analysis(){
  const {api,base}=useProject()
  const jobs=useRead(signal=>api('listTesterJobs',{signal}),'',v=>v.items.some(active)?5000:0)
  return <><h1>Задания ИИ</h1>{query('job') && <Job id={query('job')}/>}
    <Status request={jobs}/>{jobs.data?.items.map(j=><a className="row22" key={j.job_id} href={base+'/analysis?job='+j.job_id}>
      {operations[j.operation]} · {j.job_id.slice(0,8)}<span>{states[j.state]}</span></a>)}
    {jobs.data?.items.length===0 && <a href={base+'/brief'}>Начните с описания задачи</a>}</>
}
export function Questions(){
  const {api,base}=useProject()
  const profiles=useRead(signal=>api('listProfiles',{signal}))
  return <><h1>Требования и вопросы</h1>
    {query('profile_id') && <Selected/>}
    <Status request={profiles}/>{profiles.data?.items.map(p=><a key={p.id+p.revision} className="row22" href={base+'/questions?profile_id='+p.id+'&revision='+p.revision}>Профиль {p.id} · v{p.revision}</a>)}
    {profiles.data?.items.length===0 && <a href={base+'/analysis'}>Откройте результаты анализа</a>}</>
}
function Selected(){
  const {api}=useProject()
  const profile=useRead(signal=>api('readAgentProfile',{ids:[query('profile_id')],query:{revision:query('revision')},signal}))
  return <><Status request={profile}/>{profile.data && (String(profile.data.revision)===query('revision') && profile.data.id===query('profile_id')?<Answers p={profile.data}/>:<p role="alert">Редакция не совпадает. Выберите профиль заново.</p>)}</>
}
function Answers({p}:{p:ProfileRecord}){
  const {api,base,edit}=useProject()
  const [values,set]=useState<Record<string,string>>({})
  const [cost,limit]=useState('0')
  const task=useAction()
  const probe=query('probe')
  const answers=p.content.questions.flatMap(q=>values[q.key]?.trim()?[{question:q.key,answer:values[q.key].trim()}]:[])
  return <section className="card22">
    <h2>Профиль · v{p.revision}</h2>
    {p.content.limitations.map((l,i)=><p key={i} className="amber">{l}</p>)}
    {p.content.requirements.map(r=><article key={r.key}><b>{r.statement}</b>
      <p>{r.confirmed?'Подтверждено':'Допущение'} · {r.source} · {r.key}</p>
      <p>{r.observations.join(' · ') || 'Нет наблюдений'} {r.gap}</p><small>{r.evidence.join(', ')}</small></article>)}
    {p.content.questions.map(q=><article key={q.key}>
      <Field label={q.text} multi value={values[q.key]||''} change={v=>set({...values,[q.key]:v})}/>
      <small>{q.reason} · Заблокировано — {q.blocks.join(', ')||'ничего'}</small></article>)}
    {probe && <p>Добавить наблюдения пробы {probe}</p>}
    {edit && <>
      <Field label="Лимит уточнения, ₽" value={cost} type="number" change={limit}/>
      <Actions task={task}>
        <button disabled={(!answers.length&&!probe)||!cost||Number(cost)<0} onClick={()=>task.run(async()=>{
          const job=await api('refineProfile',{body:{profile:ref(p),answers,probe_run_ids:probe?[probe]:[],limits:budget(Number(cost))}})
          go(base+'/analysis?job='+job.job_id)
        })}>Сохранить ответы и уточнить</button>
        {!answers.length && !probe && <a className="primary" href={base+'/tester?profile_id='+p.id+'&revision='+p.revision}>Перейти к плану</a>}
      </Actions>
    </>}
  </section>
}
