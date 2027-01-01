import { useState } from 'react'
import { useProject, useRead, useAction, query, go, demo } from './hooks'
import { money } from './client'
import { Actions, Status, Field, Details } from './ui'
import type { RoleInput, Sale } from './platform'

export function Projects(){
  const {api}=useProject()
  const [q,set]=useState('')
  const [name,title]=useState('')
  const task=useAction()
  const projects=useRead(async signal=>{
    const items=[]
    let cursor:string|null=''
    do {
      const page:import('./platform').ProjectPage=await api('listProjects',{signal,query:cursor?{cursor}:{}})
      items.push(...page.items); cursor=page.next_cursor
    } while(cursor)
    return items
  })
  const dest=query('next')==='orders'?'orders':'brief'
  const open=(id:string)=>'/projects/'+id+'/'+dest
  return <>
    <h1>Проекты</h1>
    <div className="grid22"><section className="card22">
      <Field label="Поиск проектов" value={q} change={set}/>
      <Status request={projects}/>
      {!projects.data?.length && projects.data && <p>Создайте проект и опишите задачу. Бота можно подключить позднее.</p>}
      {projects.data?.filter(p=>p.name.toLowerCase().includes(q.toLowerCase())).map(p=>
        <a className="row22" key={p.id} href={p.archived?'/projects/'+p.id+'/settings':open(p.id)}>{p.name}<span>{p.archived?'В архиве':'Открыть →'}</span></a>)}
    </section>
    {!demo && <form className="card22" onSubmit={e=>{e.preventDefault();void task.run(async()=>go(open((await api('createProject',{body:{name:name.trim()}})).id)))}}>
      <h2>Новый проект</h2><Field label="Название" value={name} change={title} required/>
      <Actions task={task}><button className="primary" disabled={!name.trim()}>Создать проект</button></Actions>
    </form>}</div>
  </>
}

export function Settings(){
  const {api,owner,user}=useProject()
  const project=useRead(signal=>api('getProject',{signal}))
  const members=useRead(signal=>api('listMembers',{signal}))
  const task=useAction()
  const [notice,set]=useState('')
  const p=project.data
  const list=members.data?.items
  const [revision,setRevision]=useState('')
  return <>
    <h1>Настройки проекта</h1><Status request={project}/>
    {p && <form className="card22" onSubmit={e=>{
      e.preventDefault()
      const d=new FormData(e.currentTarget)
      void task.run(async()=>{
        if(!owner)return
        const archive=d.get('archive')==='yes'
        if(archive && !confirm('Изменить статус архива?'))return
        const result=await api('updateProject',{revision:revision||p.revision,body:{name:String(d.get('name')),description:String(d.get('description')),timezone:String(d.get('timezone')),archived:archive?!p.archived:p.archived}})
        setRevision(result.revision); set('Сохранено'); project.refresh()
      })
    }}>
      <label>Название<input name="name" defaultValue={p.name} required/></label>
      <label>Описание<textarea name="description" defaultValue={p.description}/></label>
      <label>Часовой пояс<input required name="timezone" defaultValue={p.timezone||Intl.DateTimeFormat().resolvedOptions().timeZone}/></label>
      {owner && <label className="check"><input type="checkbox" name="archive" value="yes"/>{p.archived?'Восстановить':'Архивировать'}</label>}
      {owner && <Actions task={task}><button>Сохранить</button></Actions>}
      {task.conflict && <button type="button" onClick={async()=>{const v=await api('getProject'); if(confirm('На сервере '+[v.name,v.description,v.timezone,v.archived].join(' · ')+'. Использовать эту редакцию как основу?'))setRevision(v.revision)}}>Сравнить с сервером</button>}
    </form>}
    <section className="card22"><h2>Участники</h2><Status request={members}/>
      {list?.map(m=>{
        const last=m.role==='owner' && list.filter(x=>x.role==='owner').length===1
        return <div key={m.id}>{m.name}
          <select aria-label={'Роль '+m.name} value={m.role} disabled={!owner||last} onChange={e=>{
            const role=e.target.value as RoleInput['role']
            if(confirm('Изменить права участника?'))void task.run(async()=>{await api('updateMember',{ids:[m.user_id],body:{role}});location.reload()})
          }}><option value="owner">Владелец</option><option value="editor">Редактор</option><option value="viewer">Просмотр</option></select>
          {last && owner && <small>Перед выходом назначьте второго владельца.</small>}
          {owner && !last && <button onClick={()=>confirm('Удалить участника?')&&task.run(async()=>{await api('deleteMember',{ids:[m.user_id]});if(user?.id===m.user_id)go('/projects');else members.refresh()})}>Удалить</button>}
        </div>
      })}
      {owner && <form onSubmit={e=>{
        e.preventDefault(); const f=e.currentTarget,d=new FormData(f)
        void task.run(async()=>{await api('invite',{body:{email:String(d.get('email')),role:d.get('role')==='editor'?'editor':'viewer'}});f.reset();set('Приглашение создано')})
      }}><label>Почта<input type="email" name="email" required/></label><label>Права<select name="role"><option value="viewer">Просмотр</option><option value="editor">Редактор</option></select></label><button>Пригласить</button></form>}
      <p role="status">{notice}</p>
    </section>
  </>
}

function Order({sale,refresh}:{sale:Sale;refresh:()=>void}){
  const {base,api,owner}=useProject()
  const {offer,id,revision}=sale
  const task=useAction()
  const [reason,set]=useState('')
  return <section className="card22"><h2>Сборка {offer.build_id}</h2>
    <p>Версия задания {offer.brief.revision} · {money(offer.amount_minor)} · {offer.hosting==='cloud'?'Облако':'Сервер компании'} · Лимит {offer.monthly_limit} в месяц</p>
    <p>{offer.terms}</p><p>{sale.acceptance} · {sale.payment} {sale.reason}</p>
    {offer.run_ids.map(run=><a key={run} href={base+'/runs/'+run}>Отчёт {run}</a>)}
    {owner && sale.acceptance==='proposed' && <>
      <Field label="Причина возврата" value={reason} change={set}/>
      <Actions task={task}>
        <button disabled={!reason.trim()} onClick={()=>task.run(async()=>{await api('requestChanges',{ids:[id],revision,body:{reason}});refresh()})}>Вернуть на доработку</button>
        <button disabled={!offer.run_ids.length} onClick={()=>confirm('Принять проверенную сборку '+offer.build_id+'?')&&task.run(async()=>{await api('acceptBuild',{ids:[id],revision,body:{build_id:offer.build_id,run_ids:offer.run_ids}});refresh()})}>Принять версию</button>
      </Actions></>}
    <Details label="Сведения о предложении" value={sale}/>
  </section>
}
export function Orders(){
  const {api,base}=useProject()
  const orders=useRead(signal=>api('listOrders',{signal}))
  return <><h1>Разработка агента</h1><a href={base+'/brief'}>Оформить задание на разработку →</a><Status request={orders}/>
    {orders.data?.items.length===0 && <p>Предложений пока нет. После согласования задания здесь появятся стоимость и испытанная версия.</p>}
    {orders.data?.items.map(s=><Order key={s.id+s.revision} sale={s} refresh={orders.refresh}/>)}</>
}
