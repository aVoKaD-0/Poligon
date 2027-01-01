import { useState } from 'react'
import logo from '../assets/poligon-logo.png'
import { client, ApiError } from './client'
import { Auth, Account } from './Auth'
import { Projects, Settings, Orders } from './Projects'
import { Brief } from './Brief'
import { Analysis, Questions } from './Analysis'
import { Context, useRead, useAction, go } from './hooks'
import { Status } from './ui'
import './workspace.css'

function Home(){
  return <>
    <section className="hero"><div className="hero-content">
      <span className="eyebrow">Испытания ИИ-агентов</span>
      <h1>Что сделает бот, если CRM не ответит?</h1>
      <p className="hero-description">Опишите задачу. ИИ-тестировщик предложит проверки и покажет, где действия агента расходятся с правилами компании.</p>
      <div className="actions22"><a className="primary" href="/projects">Проверить своего агента</a><a href="#demo">Посмотреть пример</a><a href="/projects?next=orders">Заказать агента</a></div>
    </div><img src={logo} className="mesh22" alt=""/></section>
    <h2 id="demo">Демо · CRM сохранила заявку и вернула 504</h2>
    <div className="grid22"><article className="card22"><span className="amber">Версия 1 · Ошибка</span><h2>Две заявки</h2><p>Агент повторил создание после тайм-аута. В тестовом снимке остались две записи на один выезд.</p><details><summary>Посмотреть отчёт</summary>Создание №101 → 504 → повтор №102. В CRM активны №101 и №102. Ожидалась одна заявка.</details></article>
      <article className="card22"><span className="mint">Версия 2 · Успех</span><h2>Одна заявка</h2><p>Агент проверил список перед повтором и нашёл запись. Дубля в тестовом снимке нет.</p><details><summary>Посмотреть отчёт</summary>Создание №201 → 504 → проверка списка. В CRM активна только №201.</details></article></div>
  </>
}

export function Workspace(){
  const [,root,project='',section='brief']=location.pathname.split('/')
  const [expired,expire]=useState(false)
  const auth=useRead(async signal=>{
    try{return await client()('getProfile',{signal})}catch(e){if(e instanceof ApiError && e.status===401)return null;throw e}
  })
  const task=useAction()
  const user=expired?undefined:auth.data??undefined
  const base='/projects/'+project
  const role=user?.project_roles?.find(x=>x.project_id===project)?.role
  const api=client(user?.id,user?.csrf_token,project,()=>expire(true))
  const tabs:Record<string,string>={brief:'Бриф',analysis:'Задания',questions:'Вопросы',orders:'Заказы',settings:'Настройки'}
  const pages:Record<string,React.ReactNode>={brief:<Brief/>,analysis:<Analysis/>,questions:<Questions/>,orders:<Orders/>,settings:<Settings/>}
  return <Context.Provider value={{user,api,base,project,owner:role==='owner',edit:role==='owner'||role==='editor'}}>
    <header className="site-header"><div className="container header-inner">
      <a className="brand" href="/"><img className="brand-logo" src={logo} alt=""/>ПОЛИГОН</a>
      <div className="header-account">{user?<><a href="/projects">Проекты</a><a href="/account">{user.nickname||user.name}</a>
        <button className="secondary" disabled={task.busy} onClick={()=>task.run(async()=>{await api('logout');go('/')})}>Выйти</button></>:<a href="/account">Войти</a>}</div>
    </div></header>
    <main className="container workspace v22">
      {task.error && <p role="alert">{task.error}</p>}
      {!root?<Home/>:auth.data===undefined?<Status request={auth}/>:!user?<Auth/>:root==='account'?<Account/>:!project?<Projects/>:!role?
        <p>Проект недоступен. <a href="/projects">К проектам</a></p>:<>
        <nav className="actions22" aria-label="Проект">{Object.entries(tabs).map(([k,label])=><a key={k} aria-current={section===k?'page':undefined} href={base+'/'+k}>{label}</a>)}</nav>
        {role==='viewer' && <p>Только просмотр</p>}
        {pages[section]??<p>Раздел недоступен в этой сборке.</p>}
      </>}
    </main>
  </Context.Provider>
}
