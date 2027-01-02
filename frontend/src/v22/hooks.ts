import { useState, useRef, useEffectEvent, useEffect, createContext, useContext } from 'react'
import { client, type Api, ApiError } from './client'
import type { Profile } from './platform'

export const Context = createContext<{api:Api; user?:Profile; project:string; base:string; owner:boolean; edit:boolean}>({
  api:client(),project:'',base:'',owner:false,edit:false
})
export const useProject = () => useContext(Context)
export const demo = import.meta.env.MODE==='offline'
export const route = () => demo ? new URL(location.hash.slice(1)||'/', 'https://demo.invalid') : location
export const query = (key:string) => new URLSearchParams(route().search).get(key) || ''
export const go = (path:string) => {
  if (!demo) return location.assign(path)
  if (location.hash==='#'+path) window.dispatchEvent(new Event('hashchange'))
  else location.hash=path
}
export const message = (error:unknown) => error instanceof Error ? error.message : 'Запрос не выполнен'

export function useRead<T>(load:(signal:AbortSignal)=>Promise<T>, key = '', poll?:(value:T)=>number) {
  const [state, set] = useState<{data?:T; error?:string; updated?:string; key:string}>({key})
  const [version, bump] = useState(0)
  const refresh = () => bump(x => x+1)
  const read = useEffectEvent(load)
  const interval = useEffectEvent((data:T)=>poll?.(data))
  useEffect(() => {
    const controller = new AbortController()
    const {signal} = controller
    let timer:number | undefined
    read(signal).then(data => {
      if (signal.aborted) return
      set({key,data,updated:new Date().toLocaleTimeString('ru-RU')})
      const ms = interval(data)
      if (ms) timer = window.setTimeout(refresh,ms)
    }).catch(e => {
      if (!signal.aborted) set(prev => ({key,error:message(e),data:prev.key === key && !(e instanceof ApiError && [401,403,404].includes(e.status)) ? prev.data : undefined}))
    })
    return () => { controller.abort(); clearTimeout(timer) }
  },[key,version])
  return {...(state.key === key ? state : {}),refresh}
}

export function useAction() {
  const lock = useRef(false)
  const [busy, setBusy] = useState(false)
  const [error,setError] = useState('')
  const [conflict,setConflict] = useState(false)
  const run = async (fn:()=>Promise<unknown>) => {
    if (lock.current) return
    lock.current = true
    setBusy(true); setError(''); setConflict(false)
    try { await fn() } catch(e) {
      setError(message(e))
      setConflict(e instanceof ApiError && e.status === 412)
    } finally { lock.current = false; setBusy(false) }
  }
  return {run,busy,error,conflict}
}
