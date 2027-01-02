// Run on a local VITE_PLATFORM_22=true build with jsdom 31.
const {JSDOM, VirtualConsole}=require('jsdom')
const fs=require('node:fs')
const assert=require('node:assert/strict')
const script=fs.readFileSync('dist/assets/'+fs.readdirSync('dist/assets').find(f=>f.endsWith('.js')),'utf8')
const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms))
const reply=(body,status=200)=>Response.json(body,{status})
async function screen(path,api,check){
  const errors=[],requests=[]
  const vc=new VirtualConsole()
  vc.on('jsdomError',e=>errors.push(e)).on('error',e=>errors.push(e))
  const streams=[]
  const dom=new JSDOM('<div id="root"></div>',{runScripts:'outside-only',url:'https://test.invalid'+path,virtualConsole:vc})
  const w=dom.window,d=w.document
  Object.assign(w,{Response,TextEncoder,AbortSignal,AbortController,
    EventSource:class extends w.EventTarget{
      constructor(url){super();this.url=url;streams.push(this)}
      close(){this.closed=true}
    },
    fetch:async(url,init)=>{
      const body=init.body && JSON.parse(init.body)
      requests.push({url,method:init.method,body})
      try{return api(url,body)}catch(e){errors.push(e);return reply({},500)}
    }})
  Object.defineProperty(w,'crypto',{value:globalThis.crypto})
  const all=s=>Array.from(d.querySelectorAll(s))
  const text=()=>d.body.textContent
  const wait=async condition=>{
    for(let i=0;i<200;i++){
      if(errors.length)throw errors[0]
      if(condition())return
      await pause(10)
    }
    throw Error('Timeout: '+text().slice(0,400))
  }
  const button=s=>all('button').find(b=>b.textContent===s)
  const click=async s=>{await wait(()=>button(s)&&!button(s).matches(':disabled'));button(s).click();await pause(15)}
  const set=async (name,value)=>{
    const el=d.querySelector(name==='channel'?'select':'[name="'+name+'"]')
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el),'value').set.call(el,value)
    el.dispatchEvent(new w.Event(name==='channel'?'change':'input',{bubbles:true}))
    await pause(5)
  }
  try{
    w.eval(script)
    await check({click,set,wait,button,requests,streams,text,w})
    if(errors.length)throw errors[0]
  }finally{w.close()}
}
async function auth(channel){
  const mfa=channel==='username'
  const contact={email:'test@example.org',phone:'+12025550123',username:'old-login'}[channel]
  const code=mfa?'001234':'00123456'
  await screen('/projects',url=>{
    if(url==='/api/v1/me')return reply({},401)
    if(url.endsWith('/login'))return reply({challenge_id:'m',methods:['totp']},202)
    if(url.endsWith('/register'))return reply({challenge_id:'c',resend_after:30},202)
    if(url.endsWith('/verify'))return reply({error:{code:'INVALID_CODE'}},400)
    throw Error(url)
  },async({wait,set,click,requests,w,text})=>{
    await wait(()=>text().includes('Способ входа'))
    if(!mfa){await click('Создать аккаунт');await set('nickname','Demo')}
    await set('channel',channel)
    await set('contact',contact)
    await set('password','test-password-12345')
    await click(mfa?'Войти':'Получить код')
    await wait(()=>text().includes(mfa?'Код из приложения':'Код подтверждения'))
    const submitted=requests.at(-1).body
    assert.equal(submitted[channel],contact)
    assert.equal(Object.keys(submitted).filter(k=>['email','phone','username'].includes(k)).length,1)
    await set('code',code)
    await click('Подтвердить')
    await wait(()=>text().includes('INVALID_CODE'))
    assert.equal(requests.at(-1).body[mfa?'totp':'code'],code)
    assert.equal(w.location.search,'')
    assert.equal(w.localStorage.length+w.sessionStorage.length,0)
  })
  console.log('OK: '+channel+', challenge and leading zeroes')
}
const profile=role=>reply({id:'u',name:'Demo',csrf_token:'test',project_roles:[{project_id:'p',role}]})
async function stream(){
  let finished=false
  await screen('/projects/p/runs/r',url=>{
    if(url.endsWith('/me'))return profile('viewer')
    if(url.endsWith('/runs/r'))return reply({id:'r',status:finished?'completed':'running',revision:finished?'2':'1',last_event_cursor:'42',session_count:0})
    if(url.includes('/sessions'))return reply({items:[],next_cursor:null})
    if(url.endsWith('/report'))return reply({pass_rate:{denominator:0,excluded:0},artifact_refs:[]})
    throw Error(url)
  },async({streams,wait,text,requests,button,w})=>{
    await wait(()=>streams.length>0)
    assert.ok(streams.at(-1).url.endsWith('after_cursor=42'))
    assert.equal(button('Отменить'),undefined)
    streams.at(-1).onerror()
    await wait(()=>text().includes('Поток прерван'))
    finished=true
    streams.at(-1).dispatchEvent(new w.Event('stream.reset'))
    await wait(()=>text().includes('Завершён'))
    await wait(()=>streams.every(s=>s.closed))
    assert.ok(requests.every(x=>x.method==='GET'))
  })
  console.log('OK: viewer, SSE interruption, stream.reset and snapshot recovery')
}
async function conflict(){
  await screen('/projects/p/brief?id=b',(url,body)=>{
    if(url.endsWith('/me'))return profile('editor')
    if(url.endsWith('/briefs'))return reply({items:[]})
    if(url.endsWith('/briefs/b'))return body?reply({error:{code:'REVISION_MISMATCH'}},412):reply({id:'b',revision:2,state:'draft',content:{goal:'Сервер',language:'ru',allowed:[],forbidden:[],success:[],sources:[]}})
    throw Error(url)
  },async({wait,w,click,text})=>{
    await wait(()=>text().includes('Сервер'))
    const area=w.document.querySelector('textarea')
    Object.getOwnPropertyDescriptor(w.HTMLTextAreaElement.prototype,'value').set.call(area,'Мой текст')
    area.dispatchEvent(new w.Event('input',{bubbles:true}))
    await click('Сохранить черновик')
    await click('Загрузить для сравнения')
    await wait(()=>text().includes('Мои изменения'))
    assert.equal(area.value,'Мой текст')
  })
  console.log('OK: 412 preserves edited brief')
}
async function main(){
  for(const k of ['email','phone','username'])await auth(k)
  await conflict()
  await stream()
}
main().catch(e=>{console.error(e);process.exitCode=1})
