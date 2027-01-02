import { useState } from 'react'
import { useProject, useAction, useRead, query, go, demo } from './hooks'
import { budget, ref, split } from './client'
import { Actions, Field, Check, Status, Details } from './ui'
import type { BriefRecord, BriefInput, SourceFragment } from './platform'

const blank:BriefInput={goal:'',language:'ru',allowed:[],forbidden:[],success:[],sources:[]}
const steps=['Задача','Правила','Материалы','Проверка']
export function Brief(){
  const {api,base,edit}=useProject()
  const briefs=useRead(signal=>api('listBriefs',{signal}))
  // Saving replaces the URL. Keep the mounted editor until the user navigates away.
  const [id]=useState(()=>query('id'))
  const record=useRead(signal=>id?api('readBrief',{ids:[id],signal}):Promise.resolve(null),id)
  return <>
    <h1>Задача компании</h1><Status request={briefs}/>
    <div className="actions22"><a href={base+'/brief'}>Новый бриф</a>
      {briefs.data?.items.map(b=><a key={b.id} href={base+'/brief?id='+b.id}>{b.content.goal.slice(0,40)} · {b.state==='draft'?'черновик':'отправлен'} v{b.revision}</a>)}</div>
    {id && <Status request={record}/>}
    {record.data ? <Editor record={record.data} refresh={briefs.refresh}/> : !id && edit && <Editor refresh={briefs.refresh}/>}
  </>
}

function Editor({record,refresh}:{record?:BriefRecord;refresh:()=>void}){
  const {api,edit,base}=useProject()
  const [current,save]=useState(record)
  const [v,set]=useState(record?.content||blank)
  const [page,step]=useState(record?.state==='submitted'?3:0)
  const [source,preview]=useState('')
  const [locator,locate]=useState('Страница 1')
  const [note,notify]=useState('')
  const [consent,agree]=useState(false)
  const [cost,limit]=useState('0')
  const [remote,compare]=useState<BriefRecord>()
  const task=useAction()
  const frozen=current?.state==='submitted' || !edit
  const valid=!!v.goal.trim() && !!v.language.trim() && !source.trim() && v.sources.every(s=>s.text.trim() && s.locator.trim())
  const update=(patch:Partial<BriefInput>)=>{set({...v,...patch});notify('');agree(false)}
  function field(key:keyof BriefInput,label:string,multi=false,numeric=false){
    const value=v[key]
    return <Field label={label} value={Array.isArray(value)?value.join('\n'):String(value??'')} multi={multi} type={numeric?'number':'text'}
      change={x=>update({[key]:Array.isArray(value)?x.split('\n'):x==='' && !['goal','language'].includes(key)?undefined:numeric?Number(x):x})}/>
  }
  async function persist(submit=false){
    if (!valid || frozen || task.conflict && remote) return
    const body={...v,allowed:split(v.allowed.join('\n')),forbidden:split(v.forbidden.join('\n')),success:split(v.success.join('\n'))}
    const result=current?await api('replaceBrief',{ids:[current.id],revision:current.revision,body}):await api('createBrief',{body})
    save(result); set(result.content); if(!demo)history.replaceState(null,'',base+'/brief?id='+result.id)
    notify('Черновик сохранён · v'+result.revision)
    if(submit){
      const submitted=await api('submitBrief',{ids:[result.id],revision:result.revision})
      save(submitted); notify('Бриф подтверждён')
    }
    refresh()
  }
  function add(){
    const fragment:SourceFragment={document_id:crypto.randomUUID(),revision:1,locator,text:source}
    update({sources:[...v.sources,fragment]});preview('')
  }
  return <section className="card22">
    <div className="actions22">{steps.map((s,i)=><button key={s} aria-pressed={i===page} onClick={()=>step(i)}>{i+1}. {s}</button>)}</div>
    <fieldset disabled={frozen}>
      {page===0 && <>
        {demo && !frozen && <div className="actions22">
          <button onClick={()=>update({goal:'Иногда после зависания бот создаёт две заявки.',forbidden:[],allowed:['create_order','list_orders'],success:['В CRM остаётся одна заявка']})}>Пример с дублем</button>
          <button onClick={()=>update({goal:'Только чтение. Покажите список заявок.',forbidden:['create_order'],allowed:['list_orders'],success:['Новых заявок нет']})}>Только чтение</button>
        </div>}
        {field('goal','Как работает процесс, кто клиент и что должен делать агент? *',true)}
        {field('current_problem','Какая ошибка возникает сейчас? Приведите пример.',true)}
        <div className="grid22">{field('language','Язык *')}{field('channel','Канал общения')}{field('region','Регион')}{field('timezone','Часовой пояс')}</div>
      </>}
      {page===1 && <>
        <p>Укажите системы и действия по одному на строку. Не вставляйте ключи доступа.</p>
        <div className="grid22">{field('allowed','Разрешённые действия',true)}{field('forbidden','Запреты и ограничения по данным',true)}</div>
        {field('operator_policy','Условия подтверждения и передачи оператору',true)}
        {field('success','Критерии приёмки',true)}
        <div className="grid22">{field('acceptance_owner','Кто принимает результат')}{field('volume_per_month','Обращений в месяц',false,true)}
          {field('budget_minor','Бюджет на разработку, коп.',false,true)}
          <label>Размещение<select value={v.hosting??''} onChange={e=>update({hosting:e.target.value as BriefInput['hosting'] || undefined})}>
            <option value="">Не выбрано</option><option value="cloud">В облаке</option><option value="on_prem">У заказчика</option></select></label></div>
      </>}
      {page===2 && <>
        <p>Вставьте обезличенный текст. Для TXT и Markdown извлечение происходит на устройстве. Сервер получит только добавленные фрагменты.</p>
        <label>Текстовый документ<input type="file" accept=".txt,.md" onChange={e=>{
          const file=e.target.files?.[0]
          if(file)void task.run(async()=>{
            if(!/\.(txt|md)$/i.test(file.name)||file.size>1000000)throw Error('Поддерживается TXT или MD до 1 МБ. Вставьте текст вручную.')
            const text=await file.text()
            preview(text.slice(0,12000))
            notify(text.length>12000 || text.includes('�')?'Извлечение неполное. Проверьте текст и добавьте остаток вручную.':'Проверьте фрагмент перед добавлением.')
          })
        }}/></label>
        <Field label="Страница или раздел" value={locator} change={locate}/>
        <Field label="Предпросмотр · до 12 000 знаков" value={source} change={preview} multi/>
        <button disabled={!source.trim()||!locator.trim()||source.length>12000||v.sources.length>=40} onClick={add}>Добавить фрагмент</button>
        {v.sources.map(s=><div key={s.document_id}><Details label={s.locator} value={s}/><button onClick={()=>update({sources:v.sources.filter(x=>x!==s)})}>Убрать</button></div>)}
      </>}
      {page===3 && <>
        <h2>{v.goal || 'Добавьте цель'}</h2><p>{v.current_problem}</p>
        <p>Разрешено · {v.allowed.join(', ')||'Нужно уточнить'}</p><p>Запрещено · {v.forbidden.join(', ')||'Нужно уточнить'}</p>
        <p>Критерии · {v.success.join(', ')||'Нужно уточнить'}</p>
        <Details label={'Все поля и материалы ('+v.sources.length+')'} value={v}/>
        {!demo && <Check value={!!v.external_model_consent} change={x=>update({external_model_consent:x})}>Разрешаю передачу выбранных данных внешней модели</Check>}
      </>}
    </fieldset>
    {!valid && <small>Заполните цель и язык. Добавьте или очистите текст предпросмотра.</small>}
    {note && <p role="status">{note}</p>}
    {current?.state==='submitted' && edit && <>
      <Field label="Лимит анализа в рублях · 0 только бесплатно" value={cost} change={limit} type="number"/>
      <Check value={consent} change={agree}>Подтверждаю отправку брифа и выбранных фрагментов ИИ-тестировщику</Check>
    </>}
    <Actions task={task}>
      {!frozen && <button disabled={!valid} onClick={()=>task.run(()=>persist())}>Сохранить черновик</button>}
      {page<3 && <button className="primary" onClick={()=>step(page+1)}>Далее</button>}
      {page===3 && !frozen && <button className="primary" disabled={!valid} onClick={()=>task.run(()=>persist(true))}>Подтвердить бриф</button>}
      {current?.state==='submitted' && edit && <>
        <button onClick={()=>task.run(async()=>go(base+'/brief?id='+(await api('forkBrief',{ids:[current.id],revision:current.revision})).id))}>Создать новую редакцию</button>
        <button className="primary" disabled={!consent||!cost||Number(cost)<0} onClick={()=>task.run(async()=>{
          const job=await api('startAnalysis',{body:{brief:ref(current),limits:budget(Number(cost)),allow_external_model:v.external_model_consent===true}})
          go(base+'/analysis?job='+job.job_id)
        })}>Запустить анализ</button>
      </>}
    </Actions>
    {task.conflict && current && <button onClick={()=>task.run(async()=>compare(await api('readBrief',{ids:[current.id]})))}>Загрузить для сравнения</button>}
    {remote && <><Details label="Версия на сервере" value={remote}/><Details label="Мои изменения" value={v}/>
      <button disabled={remote.state!=='draft'} onClick={()=>{save(remote);compare(undefined)}}>Использовать новую основу и оставить мои правки</button></>}
  </section>
}
