// Run after npm run demo with jsdom 31 installed in a separate test environment.
const {JSDOM, VirtualConsole}=require('jsdom')
const {readFileSync}=require('node:fs')
const assert=require('node:assert/strict')
const errors=[]
const vc=new VirtualConsole()
vc.on('jsdomError',e=>errors.push(e)).on('error',e=>errors.push(e))
const dom=new JSDOM(readFileSync('dist/Poligon-2.2-demo.html','utf8'),{
  url:'file:///demo.html',runScripts:'dangerously',virtualConsole:vc,
  beforeParse(w){
    Object.assign(w,{Response,TextEncoder,AbortSignal,AbortController,scrollTo(){}})
    Object.defineProperty(w,'crypto',{value:globalThis.crypto})
  }
})
const w=dom.window,d=w.document
const all=selector=>Array.from(d.querySelectorAll(selector))
const text=()=>d.getElementById('root').textContent
const find=label=>all('a,button').find(x=>x.textContent.trim()===label)
async function wait(condition,what){
  for(let i=0;i<150;i++){
    if(errors.length)throw errors[0]
    if(condition())return
    await new Promise(resolve=>setTimeout(resolve,10))
  }
  throw Error('Missing '+what+' at '+w.location.hash+' '+text().slice(0,860))
}
const has=s=>wait(()=>text().includes(s),s)
async function click(label){
  await wait(()=>find(label)&&!find(label).matches(':disabled'),label)
  find(label).click()
  await new Promise(resolve=>setTimeout(resolve,15))
}
function check(label){
  const item=all('label').find(l=>l.textContent.includes(label))?.querySelector('input[type=checkbox]')
  assert.ok(item,label)
  assert.equal(item.checked,false)
  item.click()
}
async function set(selector,value){
  await wait(()=>all(selector).some(x=>x.tagName!=='SELECT'||Array.from(x.options).some(o=>o.value===value)),value)
  const el=all(selector).find(x=>x.tagName!=='SELECT'||Array.from(x.options).some(o=>o.value===value))
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el),'value').set.call(el,value)
  el.dispatchEvent(new w.Event(el.tagName==='SELECT'?'change':'input',{bubbles:true}))
}
async function brief(read){
  await click(read?'Только чтение':'Пример с дублем')
  await click('Сохранить черновик')
  await has('Черновик сохранён')
  await click('4. Проверка')
  await click('Подтвердить бриф')
  await has('Бриф подтверждён')
  assert.ok(find('Запустить анализ').disabled)
  check('Подтверждаю отправку')
  await click('Запустить анализ')
  await click('Открыть результат')
  await has(read?'Что можно прочитать?':'Сколько заявок')
  await set('textarea',read?'Только список заявок':'Одна заявка')
  await click('Сохранить ответы и уточнить')
  await click('Открыть результат')
  await has('Подтверждено')
  await click('Перейти к плану')
  await click('Составить план по описанию')
  await click('Открыть результат')
  await has(read?'Действия · list_orders':'Действия · create_order, list_orders')
  if(read)assert.ok(!text().includes('create_order'))
}
async function run(version){
  await click('Сохранить и проверить')
  await click('Открыть результат')
  await has('Проверка пройдена')
  await set('select','agent')
  await set('select',version)
  assert.ok(find('Согласовать').disabled)
  check('Подтверждаю изоляцию')
  await click('Согласовать')
  await click('Опубликовать план')
  await click('Запустить испытание')
  await has('Отчёт о прогоне')
}
async function main(){
  await click('Начать проверку')
  await brief(false)
  await run('v1')
  await has('Заявок в снимке · 2')
  await has('Ошибка агента')
  await has('504')
  await click('Диалог')
  assert.ok(!text().includes('Без текста'))
  await click('Проверить исправление по копии плана')
  await click('Создать копию для новой версии')
  await run('v2')
  await has('Заявок в снимке · 1')
  await has('C1 · Исправлено')
  await click('Запросить пояснение ИИ')
  await click('Открыть результат')
  await has('Объяснение ИИ')
  await has('C1 · Исправлено')
  console.log('OK: 504, v1 fail, fork, v2 pass, comparison, explanation')
  await click('Бриф')
  await brief(true)
  await run('v1')
  await has('Заявок в снимке · 0')
  await has('Завершён · Пройдено')
  console.log('OK: read-only brief, no writes, no orders')
}
main().catch(e=>{console.error(e);process.exitCode=1}).finally(()=>w.close())
