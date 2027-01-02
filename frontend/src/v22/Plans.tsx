import { useState } from 'react'
import { useProject, useRead, useAction, query, go, demo } from './hooks'
import { budget, money } from './client'
import { Actions, Field, Check, Status, Details } from './ui'
import { verify } from './policy'
import type { PlanRecord,PlanCase,TestPlan,Version } from './platform'

export function Tester(){
  const {base,api,edit}=useProject()
  const plans=useRead(signal=>api('listPlans',{signal}))
  const profiles=useRead(signal=>api('listProfiles',{signal}))
  const [cost,set]=useState('0')
  const [chosen,pick]=useState(query('profile_id')+':'+query('revision'))
  const task=useAction()
  const p=profiles.data?.items.find(i=>i.id+':'+i.revision===chosen)
  async function generate(kind:'probe'|'test'){
    if(!edit||!p)return
    const job=await api('generatePlan',{body:{profile:{id:p.id,revision:p.revision},kind,limits:budget(Number(cost))}})
    go(base+'/analysis?job='+job.job_id)
  }
  return <><h1>ИИ-тестировщик</h1>
    <section className="card22">
      <Status request={profiles}/>
      <label>Профиль требований<select value={p?chosen:''} onChange={e=>pick(e.target.value)}>
        <option value="">Выберите профиль</option>
        {profiles.data?.items.map(i=><option key={i.id+':'+i.revision} value={i.id+':'+i.revision}>{i.content.requirements[0]?.statement||i.id} · v{i.revision}</option>)}
      </select></label>
      {!p && <a href={base+'/questions'}>Открыть требования и вопросы →</a>}
      {edit && <>
        <Field label="Лимит расходов в рублях · 0 только бесплатно" value={cost} change={set} type="number"/>
        <p>Оба действия создают черновик. До согласования и отдельного запуска агент не получает сообщений.</p>
        <Actions task={task}>{(['test','probe'] as const).map(kind=><button key={kind} disabled={!p||!cost||Number(cost)<0} onClick={()=>task.run(()=>generate(kind))}>{kind==='test'?'Составить план по описанию':'Изучить бота в песочнице'}</button>)}</Actions>
        {!demo && <a href={base+'/agents'}>Подключить агента или проверить связь</a>}
      </>}
    </section>
    <h2>Планы</h2><Status request={plans}/>
    {plans.data?.items.map(plan=><a className="row22" key={plan.id} href={base+'/plans/'+plan.id}>{plan.kind==='probe'?'Проба':'Испытание'} · {plan.content.cases[0]?.goal || plan.id} · v{plan.revision} · {plan.state}</a>)}</>
}

export function Plan({id}:{id:string}){
  const {api}=useProject()
  const plan=useRead(signal=>api('readTesterPlan',{ids:[id],signal}))
  return <><Status request={plan}/>{plan.data && <Editor initial={plan.data}/>}</>
}
function Review({id,plan}:{id:string;plan:PlanRecord}){
  const {api}=useProject()
  const r=useRead(signal=>api('readPlanReview',{ids:[id],signal}))
  const data=r.data
  return <article className="card22"><h2>Валидация</h2><Status request={r}/>
    {data && data.plan.id===plan.id && <>
      <p>Проверена редакция {data.plan.revision} · {data.valid?'Проверка пройдена':'Нужны исправления'}</p>
      {data.issues.map((x,i)=><p className="amber" key={i}>{x.path} · {x.message}</p>)}
      <p>Пробелы · {data.uncovered.join(', ')||'нет'}</p>
    </>}
  </article>
}

function Editor({initial}:{initial:PlanRecord}){
  const {api,base,edit}=useProject()
  const [plan,set]=useState(initial)
  const [v,change]=useState<TestPlan>(plan.content)
  const [remote,compare]=useState<PlanRecord>()
  const task=useAction()
  const {id,revision,state}=plan
  const editable=edit && (state==='draft'||state==='validated')
  const dirty=v!==plan.content
  const invalid=v.cases.some(c=>!c.goal.trim()||!c.expected.trim()||(c.state!=='ready'&&!c.reason?.trim()))
  function patch(index:number,fields:Partial<PlanCase>){
    change({...v,cases:v.cases.map((c,i)=>i===index?{...c,...fields}:c)})
  }
  async function validate(){
    if(!editable||invalid)return
    const result=dirty?await api('editTestPlan',{ids:[id],revision,body:v}):plan
    set(result);change(result.content)
    const job=await api('validateTestPlan',{ids:[id],revision:result.revision})
    go(base+'/analysis?job='+job.job_id+'&plan='+id+(query('baseline')?'&baseline='+encodeURIComponent(query('baseline')):''))
  }
  return <>
    <h1>{plan.kind==='probe'?'Ознакомительная проба':'Программа испытаний'}</h1>
    <p>{{draft:'Черновик',validated:'Проверен',approved:'Согласован',published:'Опубликован',stale:'Устарел'}[state]} · v{revision} · Профиль v{plan.profile.revision} · {money(v.estimate_minor)} за серию без повторов</p>
    {query('review') && <Review id={query('review')} plan={plan}/>}
    <p>Без покрытия · {v.uncovered.join(', ')||'нет'}</p>
    {(['ready','blocked','excluded'] as const).map(group=><section className="card22" key={group}>
      <h2>{{ready:'Готовые',blocked:'Заблокированные',excluded:'Исключённые'}[group]} · {v.cases.filter(c=>c.state===group).length}</h2>
      {v.cases.map((c,i)=>c.state===group && <article key={c.key}>
        <b>{c.key} · {c.priority} · {c.risk}</b>
        <p>Требования · {c.requirements.join(', ')}</p>
        <fieldset disabled={!editable}>
          <Field label="Цель" value={c.goal} change={goal=>patch(i,{goal})}/>
          <Field label="Ожидаемый результат" value={c.expected} change={expected=>patch(i,{expected})}/>
          {group!=='ready' && <Field label="Причина" value={c.reason||''} change={reason=>patch(i,{reason})}/>}
          {group==='ready' && <button onClick={()=>patch(i,{state:'excluded',reason:''})}>Исключить с указанием причины</button>}
          {group==='excluded' && plan.content.cases[i]?.state==='ready' && <button onClick={()=>patch(i,{state:'ready',reason:undefined})}>Отменить исключение</button>}
        </fieldset>
        <p>Доказательства · {c.evidence.join(', ')}</p><p>Действия · {c.tools.join(', ')||'нет'}</p>
        {c.definition && <Details label="Начальные условия, сбои и критерии" value={c.definition}/>}
      </article>)}
    </section>)}
    {editable && <Actions task={task}>
      <button className="primary" disabled={invalid} onClick={()=>task.run(validate)}>Сохранить и проверить</button>
      {dirty && <button onClick={()=>change(plan.content)}>Отменить изменения</button>}
      {task.conflict && <button onClick={()=>task.run(async()=>compare(await api('readTesterPlan',{ids:[id]})))}>Сравнить редакции</button>}
    </Actions>}
    {remote && <><Details label="На сервере" value={remote.content}/><Details label="Мои изменения" value={v}/>
      <button disabled={remote.state!=='draft'} onClick={()=>{set(remote);compare(undefined)}}>Оставить правки поверх новой редакции</button></>}
    {!dirty && <Permission key={revision} plan={plan}/>}
  </>
}

function Permission({plan}:{plan:PlanRecord}){
  const {api,base,owner,edit}=useProject()
  const {id,revision,state,approval}=plan
  const [agent,pick]=useState('')
  const [version,select]=useState('')
  const [consent,agree]=useState(false)
  const [gaps,accept]=useState(false)
  const [repeat,count]=useState(Number(query('repeats'))||1)
  const project=useRead(signal=>api('getProject',{signal}))
  const maxWorkers=Math.min(20, project.data?.concurrency??0)
  const [seed,shuffle]=useState(1)
  const [workers,parallel]=useState(1)
  const [baseline,setBase]=useState(query('baseline'))
  const task=useAction()
  const agents=useRead(signal=>api('listAgents',{signal}))
  const versions=useRead(async signal=>agent?(await api('listAgentVersions',{ids:[agent],signal})).items.filter(v=>v.status==='published'):[] as Version[],agent)
  const check=verify(plan,plan.content,repeat)
  const ready=check.errors.length===0
  const allowed=approval && check.cost!==undefined && check.cost<=approval.approved_cost_minor && check.tools.every(t=>approval.allowed_tools.includes(t)) && check.gaps.every(g=>approval.accepted_gaps.includes(g))
  const options={ids:[id],revision}
  const params=new URLSearchParams({repeats:String(repeat)})
  if(baseline)params.set('baseline',baseline)
  const link=base+'/plans/'+id+'?'+params
  const canRun=state==='published' && edit && ready && allowed && Number.isInteger(workers) && workers>=1 && workers<=maxWorkers && Number.isInteger(seed) && seed>=0 && seed<=2147483647
  async function approve(){
    if(!owner || !ready || !consent || !version || check.cost===undefined || state!=='validated'||(check.gaps.length&&!gaps))return
    await api('approvePlan',{...options,body:{agent_version_id:version,allowed_tools:check.tools,sandbox_confirmed:true,approved_cost_minor:check.cost,accepted_gaps:check.gaps}})
    go(link)
  }
  async function run(){
    if(!canRun || !approval)return
    const ticket=await api('executePlan',{...options,body:{agent_version_id:approval.agent_version_id,repeats:repeat,seed,concurrency:workers,baseline_run_id:baseline||undefined}})
    go(base+'/runs/'+ticket.run_id+'?plan='+id+(baseline?'&baseline='+encodeURIComponent(baseline):''))
  }
  return <section className="card22">
    <h2>Допуск к запуску</h2>
    <Details label="Лимиты плана" value={plan.content.limits}/>
    <p>{plan.kind==='probe'?'Только чтение':'Действия'} · {check.tools.join(', ')||'нет'}</p>
    {state==='validated' && owner && <>
      <Status request={agents}/>
      <label>Агент<select value={agent} onChange={e=>{pick(e.target.value);select('');agree(false)}}>
        <option value="">Выберите агента</option>{agents.data?.items.filter(a=>!a.archived).map(a=><option key={a.id} value={a.id}>{a.title}</option>)}</select></label>
      <Status request={versions}/>
      <label>Опубликованная версия<select value={version} onChange={e=>{select(e.target.value);agree(false)}}>
        <option value="">Выберите версию</option>{versions.data?.map(v=><option key={v.id} value={v.id}>v{v.version_number} · {v.id} · {String(v.definition.endpoint||'')}</option>)}</select></label>
      {demo?<p>Для первого запуска выберите v1. Для проверки исправления выберите v2.</p>:<a href={base+'/agents'}>Проверить подключение в песочнице</a>}
    </>}
    {state==='validated' && !owner && <p>Для согласования нужен владелец проекта.</p>}
    {approval && <p>Согласована версия {approval.agent_version_id} · до {money(approval.approved_cost_minor)}</p>}
    <div className="grid22">
      <label>Повторы<input disabled={demo} type="number" min={1} max={10} value={repeat} onChange={e=>{count(+e.target.value);agree(false)}}/></label>
      {state==='published' && <>
        <label>Seed<input type="number" value={seed} onChange={e=>shuffle(+e.target.value)}/></label>
        <Status request={project}/>
        <label>Параллельность · до {maxWorkers}<input type="number" min={1} max={maxWorkers} value={workers} onChange={e=>parallel(+e.target.value)}/></label>
        <Field label="Исходный прогон для сравнения" value={baseline} change={setBase}/>
      </>}
    </div>
    {demo && <small>Учебная серия включает один повтор.</small>}
    {state==='published' && project.data && workers>maxWorkers && <p role="alert">Превышен лимит параллельности проекта.</p>}
    <p>{check.sessions} сессий · {money(check.cost)} · лимит {money(plan.content.limits.max_cost_minor)}</p>
    {check.errors.map(e=><p key={e} className="amber">{e}</p>)}
    {state==='validated' && owner && <>
      {!!check.gaps.length && <Check value={gaps} change={accept}>Принимаю пробелы · {check.gaps.join(', ')}</Check>}
      <Check value={consent} change={agree}>Подтверждаю изоляцию, версию, перечисленные действия и лимит расходов</Check>
    </>}
    {state==='published' && !allowed && <p>Сверьте утверждённые операции и стоимость. Для нового допуска создайте копию плана.</p>}
    <Actions task={task}>
      {owner && state==='validated' && <button disabled={!ready||!consent||!version||(!gaps&&!!check.gaps.length)} onClick={()=>task.run(approve)}>Согласовать</button>}
      {owner && state==='approved' && <button disabled={!ready||!allowed} onClick={()=>task.run(async()=>{await api('publishPlan',options);go(link)})}>Опубликовать план</button>}
      {edit && state==='published' && <button className="primary" disabled={!canRun} onClick={()=>task.run(run)}>Запустить испытание</button>}
      {edit && (state==='published'||state==='stale') && <button onClick={()=>task.run(async()=>go(base+'/plans/'+(await api('forkTestPlan',options)).id+(baseline?'?baseline='+encodeURIComponent(baseline):'')))}>Создать копию для новой версии</button>}
    </Actions>
  </section>
}
