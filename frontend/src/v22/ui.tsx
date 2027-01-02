import type { ReactNode } from 'react'
export function Status({request:r}:{request:{data?:unknown; error?:string; updated?:string; refresh:()=>void}}) {
  return r.error ? <p role="alert">{r.error} <button type="button" onClick={r.refresh}>Повторить запрос</button></p>
    : r.data === undefined ? <p role="status">Загружаем…</p> : <small>Обновлено в {r.updated}</small>
}
export function Field({label,value,change,multi,required,type='text',hint}:{label:string;value:string;change:(v:string)=>void;multi?:boolean;required?:boolean;type?:string;hint?:string}) {
  const props = {value,required,placeholder:hint}
  return <label>{label}{multi ? <textarea {...props} rows={3} onChange={e=>change(e.target.value)}/>
    : <input {...props} type={type} onChange={e=>change(e.target.value)}/>}</label>
}
export function Check({children,value,change}:{children:ReactNode;value:boolean;change:(v:boolean)=>void}) {
  return <label className="check"><input type="checkbox" checked={value} onChange={e=>change(e.target.checked)}/>{children}</label>
}
export function Actions({task,children}:{task:{busy:boolean;error:string};children:ReactNode}) {
  return <>{task.error && <p role="alert">{task.error}</p>}<fieldset className="actions22" disabled={task.busy}>{children}</fieldset></>
}
export function Details({label,value}:{label:string;value:unknown}) {
  return <details><summary>{label}</summary><pre>{JSON.stringify(value,null,2)}</pre></details>
}
