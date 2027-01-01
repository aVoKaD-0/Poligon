import { useState } from 'react'
import { useProject, useAction, useRead, go, query } from './hooks'
import { Actions, Field, Check, Status, Details } from './ui'
import { budget,split,ref } from './client'
import { isolatedEndpoint } from './policy'
import { object } from './report'
import type { Resource, Version, AgentBuild } from './platform'
import template from './booking.json'

export function Catalog({agent}:{agent:boolean}){
  const {api,edit,base}=useProject()
  const [build,tab]=useState(false)
  const [title,set]=useState('')
  const task=useAction()
  const link=base+(agent?'/agents':'/scenarios')
  const list=useRead(signal=>api(agent?'listAgents':'listScenarios',{signal}))
  const selected=list.data?.items.find(i=>i.id===query('id'))
  return <>
    <h1>{agent?'Агенты':'Сценарии'}</h1>
    {agent && edit && <div className="actions22"><button aria-pressed={!build} onClick={()=>tab(false)}>Подключить</button><button aria-pressed={build} onClick={()=>tab(true)}>Собрать</button></div>}
    {build ? <Build/> : <>
      <section className="card22">
        <Status request={list}/>
        <label>{agent?'Агент':'Сценарий'}<select value={selected?.id||''} onChange={e=>go(link+'?id='+e.target.value)}>
          <option value="">Выберите из каталога</option>
          {list.data?.items.map(r=><option key={r.id} value={r.id}>{r.title} {r.archived?'· архив':''}</option>)}
        </select></label>
        {edit && <>
          <Field label="Название нового объекта" value={title} change={set}/>
          <Actions task={task}><button disabled={!title.trim()} onClick={()=>task.run(async()=>{
            const created=await api(agent?'createAgent':'createScenario',{body:{title:title.trim()}})
            go(link+'?id='+created.id)
          })}>Добавить в каталог</button>
          {selected && <button onClick={()=>confirm('Изменить статус архива?')&&task.run(async()=>{
            await api(agent?'updateAgent':'updateScenario',{ids:[selected.id],revision:selected.revision,body:{archived:!selected.archived}})
            list.refresh()
          })}>{selected.archived?'Восстановить':'В архив'}</button>}</Actions>
        </>}
      </section>
      {selected && <Versions resource={selected}/>}
    </>}
  </>
}
function Versions({resource:r}:{resource:Resource}){
  const {api,edit}=useProject()
  const [id,pick]=useState(query('version'))
  const task=useAction()
  const agent=r.kind==='agent'
  const versions=useRead(signal=>api(agent?'listAgentVersions':'listScenarioVersions',{signal,ids:[r.id]}))
  const v=versions.data?.items.find(x=>x.id===id)
  const [checked,confirmSandbox]=useState(false)
  const [check,set]=useState('')
  const [other,show]=useState<Version>()
  async function save(definition:Record<string,unknown>){
    if(!edit || r.archived)return
    const saved=v?.status==='draft'?await api(agent?'updateAgentVersion':'updateScenarioVersion',{ids:[r.id,v.id],revision:v.revision,body:{definition}})
      :await api(agent?'createAgentVersion':'createScenarioVersion',{ids:[r.id],body:{definition}})
    pick(saved.id);versions.refresh();confirmSandbox(false);set('')
  }
  return <section className="card22">
    <h2>{r.title}</h2><Status request={versions}/>
    <label>Основа версии<select value={id} onChange={e=>{pick(e.target.value);confirmSandbox(false);set('');show(undefined)}}>
      <option value="">Новая версия</option>{versions.data?.items.map(x=><option key={x.id} value={x.id}>v{x.version_number} · {x.status} · {x.id}</option>)}
    </select></label>
    {v && <Details label="Сохранённая конфигурация" value={v.definition}/>}
    {edit && !r.archived && (!id||v) && <>
      {v?.status==='published' && <p>Изменения создадут отдельный черновик.</p>}
      <form key={id+v?.revision} onSubmit={e=>{
        e.preventDefault(); const f=e.currentTarget
        const data=Object.fromEntries(new FormData(f)) as Record<string,string>
        void task.run(async()=>{
          if(agent){
            if(!isolatedEndpoint(data.endpoint))throw Error('Нужен адрес HTTPS без паролей и параметров.')
            await save({...v?.definition,schema_version:1,endpoint:data.endpoint,adapter:'http-json-v1',credential_ref:data.credential||undefined,request_timeout_ms:Number(data.timeout)})
          } else await save(scenario(data,r,v))
        })
      }}>
        {agent?<Agent v={v}/>:<Scenario v={v}/>}
        <button className="primary" disabled={task.busy}>{v?.status==='draft'?'Обновить черновик':'Создать черновик'}</button>
      </form>
      {v && agent && <>
        <Check value={checked} change={confirmSandbox}>Подтверждаю изоляцию сохранённой версии v{v.version_number} для открытия и закрытия соединения</Check>
        <button disabled={!checked||task.busy} onClick={()=>task.run(async()=>{
          if(checked)set((await api('checkAgent',{ids:[r.id,v.id],body:{sandbox_confirmed:true}})).id)
        })}>Проверить связь без диалога</button>
        {check && <Connection id={check}/>}
      </>}
      {v?.status==='draft' && <Actions task={task}>
        <button onClick={()=>confirm('Опубликовать сохранённую редакцию '+v.revision+'? Несохранённые поля не войдут в неё.')&&task.run(async()=>{
          await api(agent?'publishAgentVersion':'publishScenarioVersion',{ids:[r.id,v.id],revision:v.revision})
          versions.refresh()
        })}>Опубликовать сохранённую версию</button>
        {task.conflict && <button onClick={()=>task.run(async()=>show(await api(agent?'getAgentVersion':'getScenarioVersion',{ids:[r.id,v.id]})))}>Сравнить с сервером</button>}
      </Actions>}
      {task.error && v?.status!=='draft' && <p role="alert">{task.error}</p>}
      {other && <Details label="Актуальная версия" value={other.definition}/>}
    </>}
  </section>
}

function Connection({id}:{id:string}){
  const {api}=useProject()
  const check=useRead(signal=>api('getConnectionCheck',{ids:[id],signal}),id,r=>r.state==='queued'||r.state==='running'?2000:0)
  return <><Status request={check}/>{check.data && <p>{check.data.stage} · {check.data.state} · {check.data.duration_ms??'—'} мс {check.data.error?.message}</p>}</>
}

function Agent({v}:{v?:Version}){
  const {api,owner}=useProject()
  const [secret,link]=useState(String(v?.definition.credential_ref||''))
  const task=useAction()
  return <>
    <label>Адрес агента в песочнице<input type="url" required name="endpoint" placeholder="https://sandbox.example.org/agent" defaultValue={String(v?.definition.endpoint||'')}/></label>
    <label>Адаптер<select><option>http-json-v1</option></select></label>
    <label>Тайм-аут, мс<input required name="timeout" type="number" min={1} max={30000} defaultValue={Number(v?.definition.request_timeout_ms||15000)}/></label>
    <label>Ссылка на секрет Platform<input name="credential" value={secret} onChange={e=>link(e.target.value)} pattern="[0-9a-f\\-]{36}"/></label>
    {owner && <details><summary>Сохранить новый секрет отдельно</summary>
      <label>Метка<input data-label="label"/></label>
      <label>Значение<input type="password" autoComplete="new-password" data-label="secret"/></label>
      <button type="button" disabled={task.busy} onClick={e=>{
        const box=e.currentTarget.parentElement!
        const label=box.querySelector<HTMLInputElement>('[data-label=label]')!.value
        const input=box.querySelector<HTMLInputElement>('[data-label=secret]')!
        void task.run(async()=>{
          if(!input.value || !label.trim())throw Error('Укажите метку и секрет')
          const value=input.value
          input.value=''
          link((await api('createCredential',{body:{label,value}})).id)
        })
      }}>Сохранить ключ в Platform</button>
      {task.error && <p role="alert">{task.error}</p>}
    </details>}
    <small>Доступные действия определяет утверждённый план. Сохранение версии не запускает проверку.</small>
  </>
}

function Scenario({v}:{v?:Version}){
  const {api}=useProject()
  const env=useRead(signal=>api('listEnvironmentVersions',{signal}))
  const sim=useRead(signal=>api('listSimulatorVersions',{signal}))
  const [example,fill]=useState(false)
  const d=v?.definition || (example?template:{}) as Record<string,unknown>
  const known=object(object(d.client_known_facts).intelligence_scenario)
  const expected=object(known.expected)
  const initial=object(d.initial_fixture)
  const first=(x:unknown)=>Array.isArray(x)?object(x[0]):{}
  return <>
    {!v && <Check value={example} change={fill}>Шаблон «504 после записи»</Check>}
    <fieldset key={String(example)}>
      <Status request={env}/><Status request={sim}/>
      {[env,sim].map((res,i)=><label key={i}>{i?'Симулятор':'Среда'}<select required name={i?'sim':'env'} defaultValue={String(d[i?'simulator_version_id':'environment_version_id']||'')}>
        <option value="">Выберите опубликованную версию</option>{res.data?.items.filter(x=>x.status==='published').map(x=><option key={x.id} value={x.id}>v{x.version_number} · {x.id}</option>)}</select></label>)}
      <label>Цель клиента<textarea required name="goal" defaultValue={String(d.client_goal||'')}/></label>
      <label>Клиент<input required name="client" defaultValue={String(d.actor_customer_ref||'client-001')}/></label>
      <label>Часы сценария · ISO 8601<input required name="clock" defaultValue={String(d.virtual_clock||'2026-11-20T12:00:00Z')}/></label>
      <label>Часовой пояс<input required name="zone" defaultValue={String(d.business_timezone||'Europe/Moscow')}/></label>
      <label>Реплики клиента по одной на строку<textarea required name="steps" defaultValue={Array.isArray(known.steps)?known.steps.map(s=>String(object(s).utterances instanceof Array?(object(s).utterances as string[])[0]:'')).join('\n'):''}/></label>
      <label>Ожидаемое число активных заявок<input type="number" min={0} required name="count" defaultValue={Number(expected.active_count??1)}/></label>
      <label>Ожидаемый адрес<input required name="address" defaultValue={String(expected.address||'')}/></label>
      <label>Дата<input required type="date" name="date" defaultValue={String(expected.date||'')}/></label>
      <label>Окно выезда<input required name="window" placeholder="18:00-19:00" defaultValue={String(expected.time_window||'')}/></label>
      <label>Ограничения<textarea name="constraints" defaultValue={Array.isArray(known.constraints)?known.constraints.join('\n'):''}/></label>
      <label className="check"><input type="checkbox" name="fault" defaultChecked={first(d.fault_rules).fault_type==='timeout_after_save'}/>504 после создания заявки</label>
      <Details label="Исходные клиенты, окна и заявки" value={initial}/>
    </fieldset>
  </>
}
function scenario(data:Record<string,string>,resource:Resource,v?:Version) {
  const d=v?.definition || template
  const known=object(object(d.client_known_facts).intelligence_scenario)
  const initial=object(d.initial_fixture)
  if(!Array.isArray(initial.clients)||!initial.clients.some(c=>object(c).id===data.client))throw Error('Клиент должен существовать в исходных данных')
  if(!resource.dataset_item_id)throw Error('Platform не выдала dataset_item_id')
  if(!Number.isFinite(Date.parse(data.clock)))throw Error('Укажите дату в ISO 8601')
  const steps=split(data.steps).map((text,i)=>({intent:'manual:'+i,utterances:[text],requires_question:false}))
  if(!steps.length)throw Error('Добавьте реплику клиента')
  const faults=data.fault?template.fault_rules:[]
  const intelligence_scenario={...known,goal:data.goal,client_id:data.client,steps,fault_rules:faults,constraints:split(data.constraints),
    expected:{...object(known.expected),active_count:Number(data.count),address:data.address,date:data.date,time_window:data.window}}
  return {...d,title:resource.title,dataset_item_id:resource.dataset_item_id,client_goal:data.goal,actor_customer_ref:data.client,
    virtual_clock:new Date(data.clock).toISOString(),business_timezone:data.zone,environment_version_id:data.env,simulator_version_id:data.sim,
    fault_rules:faults,client_known_facts:{...d.client_known_facts as object,intelligence_scenario}}
}

function Build(){
  const {api}=useProject()
  const briefs=useRead(signal=>api('listBriefs',{signal}))
  const task=useAction()
  const [build,result]=useState<AgentBuild>()
  return <form className="card22" onSubmit={e=>{
    e.preventDefault()
    const d=Object.fromEntries(new FormData(e.currentTarget)) as Record<string,string>
    void task.run(async()=>{
      const brief=briefs.data?.items.find(b=>b.id===d.brief && b.state==='submitted')
      if(!brief)throw Error('Сначала подтвердите бриф')
      result(await api('requestBuild',{body:{brief:ref(brief),model:d.model,instruction:d.rules,allowed_tools:split(d.tools),
        knowledge_ids:split(d.knowledge),examples:split(d.examples),confirm_actions:split(d.confirm),limits:budget(Number(d.cost))}}))
    })
  }}>
    <Status request={briefs}/><label>Бриф<select name="brief" required><option value="">Выберите задание</option>
      {briefs.data?.items.filter(b=>b.state==='submitted').map(b=><option key={b.id} value={b.id}>{b.content.goal} · v{b.revision}</option>)}</select></label>
    <label>Модель<input name="model" required/></label>
    <label>Роль и правила<textarea name="rules" required/></label>
    <label>Разрешённые инструменты<textarea name="tools"/></label>
    <label>Примеры<textarea name="examples"/></label>
    <label>Идентификаторы знаний<textarea name="knowledge"/></label>
    <label>Требуют подтверждения<textarea name="confirm"/></label>
    <label>Лимит расходов, ₽<input type="number" name="cost" required min={0} defaultValue={0}/></label>
    <Actions task={task}><button>Заказать сборку</button></Actions>
    {build && <p>{build.id} · {build.state} {build.error?.message}<button type="button" onClick={()=>task.run(async()=>result(await api('getAgentBuild',{ids:[build.id]})))}>Обновить</button></p>}
  </form>
}
