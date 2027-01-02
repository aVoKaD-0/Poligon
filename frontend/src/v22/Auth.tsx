import { useState, useEffect } from 'react'
import { useProject, useAction } from './hooks'
import { Actions, Status } from './ui'
import { useRead } from './hooks'
import type { EmailChallenge, SecondFactor, PasswordLoginInput } from './platform'

function Password({name='password',label='Пароль'}:{name?:string;label?:string}) {
  return <label>{label}<input required type="password" autoComplete={name==='new_password'?'new-password':'current-password'} name={name} minLength={15} maxLength={128} placeholder="От 15 символов"/></label>
}
export function Auth() {
  const {api} = useProject()
  const [mode,setMode] = useState<'login'|'register'|'reset'>('login')
  const [channel,select] = useState('email')
  const [challenge,set] = useState<EmailChallenge | SecondFactor>()
  const [until,wait] = useState(0)
  const [now,tick] = useState(Date.now)
  const [recovery,toggle] = useState(false)
  const [notice,notify] = useState('')
  const task = useAction()
  const mfa = challenge && 'methods' in challenge
  const remaining = Math.max(0, Math.ceil((until-now)/1000))
  useEffect(()=>{
    if (!remaining) return
    const id = setInterval(()=>tick(Date.now()),1000)
    return ()=>clearInterval(id)
  },[remaining])
  function switchTo(next:typeof mode) {
    set(undefined); select('email'); setMode(next); notify('')
  }
  async function submit(form:HTMLFormElement,resend=false) {
    const data = new FormData(form)
    const field = (name:string)=>String(data.get(name) || '')
    const password = field('password')
    const contact = field('contact').trim()
    const address = channel==='phone'? {phone:contact} : {email:contact}
    let ticket:EmailChallenge | SecondFactor
    if (challenge && !resend) {
      const proof = {challenge_id:challenge.challenge_id,code:field('code')}
      if (mfa) await api('verifyFactor',{body:recovery ? {challenge_id:proof.challenge_id,recovery_code:proof.code} : {challenge_id:proof.challenge_id,totp:proof.code}})
      else if (mode==='register') await api('verifyRegistration',{body:proof})
      else {
        await api('resetPassword',{body:{...proof,new_password:field('new_password')}})
        form.reset(); switchTo('login'); notify('Пароль изменён. Войдите снова.'); return
      }
      location.reload(); return
    }
    if (mode==='login') {
      const body:PasswordLoginInput = channel==='username'?{username:contact,password}:{...address,password}
      const result = await api('loginWithPassword',{body})
      if (!('challenge_id' in result)) {location.reload();return}
      ticket=result
      toggle(!result.methods.includes('totp'))
    } else if (mode==='register') ticket=await api('registerWithPassword',{body:{...address,password,nickname:field('nickname').trim()}})
    else ticket=await api('requestPasswordReset',{body:address})
    set(ticket)
    if ('resend_after' in ticket) { tick(Date.now()); wait(Date.now()+ticket.resend_after*1000) }
  }
  return <form className="card22 narrow" key={mode} onSubmit={e=>{e.preventDefault(); const f=e.currentTarget; void task.run(()=>submit(f))}}>
    <h1>{mfa?'Двухфакторный вход':challenge?'Подтвердите контакт':mode==='login'?'Вход':mode==='register'?'Регистрация':'Восстановление пароля'}</h1>
    {notice && <p role="status">{notice}</p>}
    <fieldset hidden={!!challenge}>
      {mode==='register' && <label>Ник<input required maxLength={80} name="nickname"/></label>}
      <label>Способ входа<select value={channel} onChange={e=>select(e.target.value)}>
        <option value="email">Электронная почта</option><option value="phone">Телефон</option>
        {mode==='login' && <option value="username">Логин старого аккаунта</option>}</select></label>
      <label>{channel==='phone'?'Телефон с кодом страны':channel==='email'?'Почта':'Логин'}
        <input key={channel} name="contact" autoComplete="username" required type={channel==='email'?'email':'text'} pattern={channel==='phone'?'[+][1-9][0-9]{7,14}':undefined}/></label>
      {mode!=='reset' && <Password/>}
    </fieldset>
    {challenge && <>
      <label>{mfa ? recovery?'Резервный код':'Код из приложения · 6 цифр':'Код подтверждения · 8 цифр'}
        <input key={challenge.challenge_id+String(recovery)} name="code" required autoComplete="one-time-code" inputMode={mfa && recovery?'text':'numeric'} pattern={mfa?recovery?undefined:'[0-9]{6}':'[0-9]{8}'}/></label>
      {mode==='reset' && <Password name="new_password" label="Новый пароль"/>}
      {mfa && challenge.methods.length>1 && <button type="button" onClick={()=>toggle(!recovery)}>{recovery?'Код приложения':'Резервный код'}</button>}
      {!mfa && <button type="button" disabled={!!remaining||task.busy} onClick={e=>{const f=e.currentTarget.form!;void task.run(()=>submit(f,true))}}>Отправить ещё раз {remaining || ''}</button>}
    </>}
    <Actions task={task}><button className="primary">{challenge?'Подтвердить':mode==='login'?'Войти':'Получить код'}</button>
      {challenge ? <button type="button" onClick={()=>set(undefined)}>Назад</button> : <>
        <button type="button" onClick={()=>switchTo(mode==='login'?'register':'login')}>{mode==='login'?'Создать аккаунт':'Ко входу'}</button>
        {mode==='login' && <button type="button" onClick={()=>switchTo('reset')}>Забыли пароль?</button>}</>}
    </Actions>
  </form>
}

export function Account() {
  const {api,user} = useProject()
  const task = useAction()
  const devices = useRead(signal=>api('listDevices',{signal}))
  const [contact,set] = useState<{channel:string;id:string}>()
  const [setup,start] = useState<{setup_id:string;otpauth_uri:string}>()
  const [codes,show] = useState<string[]>()
  function action(label:string,fields:string[],send:(values:Record<string,string>)=>Promise<unknown>,reload=true) {
    return <form onSubmit={e=>{
      e.preventDefault()
      const f=e.currentTarget
      const values=Object.fromEntries(new FormData(f)) as Record<string,string>
      void task.run(async()=>{await send(values); f.reset(); if(reload)location.reload()})
    }}>{fields.map(name=>name.includes('password')?<Password key={name} name={name} label={name==='current_password'?'Текущий пароль':'Новый пароль'}/>:
      <label key={name}>{{nickname:'Ник',email:'Электронная почта',phone:'Телефон',totp:'Код приложения',code:'Код подтверждения',token:'Код приглашения'}[name]}
      <input name={name} required type={name==='email'?'email':'text'} defaultValue={name==='nickname'?user?.nickname:''} pattern={name==='totp'?'[0-9]{6}':name==='code'?'[0-9]{8}':undefined}/></label>)}
      <button disabled={task.busy}>{label}</button></form>
  }
  return <>
    <h1>Личный кабинет</h1>
    {task.error && <p role="alert">{task.error}</p>}
    <div className="grid22"><section className="card22"><h2>{user?.name}</h2>
      <p>{user?.email || user?.phone || 'Добавьте контакт для восстановления доступа.'}</p>
      {action('Сохранить',['nickname'],({nickname})=>api('updateProfile',{body:{nickname}}))}
      {contact ? action('Подтвердить',['code'],({code})=>api(contact.channel==='email'?'verifyProfileEmail':'verifyPhone',{body:{challenge_id:contact.id,code}}))
        : ['email','phone'].map(channel=><details key={channel}><summary>{channel==='phone'?'Привязать телефон':'Привязать почту'}</summary>
          {action('Получить код',[channel,'current_password'],async v=>{
            const ticket=channel==='email'?await api('requestProfileEmail',{body:{email:v.email,current_password:v.current_password}})
              :await api('changePhone',{body:{phone:v.phone,current_password:v.current_password}})
            set({channel,id:ticket.challenge_id})
          },false)}</details>)}
      {action('Принять приглашение',['token'],({token})=>api('acceptInvite',{body:{token}}))}
    </section>
    <section className="card22"><h2>Защита аккаунта</h2>
      {codes ? <><p>Сохраните резервные коды. Они видны один раз.</p><pre>{codes.join('\n')}</pre><button onClick={()=>location.reload()}>Сохранила</button></>
        : user?.mfa_enabled ? action('Отключить второй фактор',['current_password','totp'],({current_password,totp})=>api('disableTotp',{body:{current_password,totp}}))
        : setup ? <><p>Добавьте ключ в приложение аутентификации</p><code>{setup.otpauth_uri}</code>
          {action('Включить',['totp'],async({totp})=>show((await api('confirmTotp',{body:{setup_id:setup.setup_id,code:totp}})).recovery_codes),false)}</>
        : action('Настроить второй фактор',['current_password'],async({current_password})=>start(await api('startTotp',{body:{current_password}})),false)}
      <details><summary>Сменить пароль</summary>{action('Сменить пароль',['current_password','new_password'],({current_password,new_password})=>api('changePassword',{body:{current_password,new_password}}))}</details>
      <details><summary>Удаление аккаунта</summary>{action('Удалить аккаунт',['current_password'],async({current_password})=>{
        if(confirm('Удалить аккаунт? Сначала передайте проекты другому владельцу.')) await api('deleteProfile',{body:{current_password}})
      })}</details>
    </section></div>
    <section className="card22"><h2>Устройства</h2><Status request={devices}/>
      {devices.data?.items.map(d=><div key={d.id}>{d.device} · {new Date(d.last_seen_at).toLocaleString('ru-RU')} {d.current?'Это устройство':<button onClick={()=>task.run(async()=>{await api('revokeDevice',{ids:[d.id]});devices.refresh()})}>Завершить сеанс</button>}</div>)}
      {action('Завершить все сеансы',['current_password'],({current_password})=>api('revokeAllDevices',{body:{current_password}}))}
    </section>
  </>
}
