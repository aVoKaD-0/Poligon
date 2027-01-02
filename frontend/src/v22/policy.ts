import type { PlanRecord, TestPlan } from './platform.ts'
const readOnly=new Set(['list_clients','get_client','search_slots','list_orders','get_order'])

export function verify(plan:PlanRecord,content:TestPlan,repeats:number) {
  const ready=content.cases.filter(c=>c.state==='ready')
  const tools=Array.from(new Set(ready.flatMap(c=>c.tools)))
  const sessions=ready.length*repeats
  const cost=content.estimate_minor==null?undefined:content.estimate_minor*repeats
  const gaps=Array.from(new Set([...content.uncovered,...content.cases.filter(c=>c.state!=='ready').map(c=>c.key)]))
  const errors:string[]=[]
  if(!ready.length) errors.push('Нет готовых случаев')
  if(sessions>Math.min(200,content.limits.max_sessions)) errors.push('Превышен лимит сессий')
  if(!Number.isInteger(repeats)||repeats<1||repeats>10) errors.push('Укажите от 1 до 10 повторов')
  if(cost===undefined || cost>content.limits.max_cost_minor) errors.push('Нет оценки или превышен лимит расходов')
  if(content.cases.some(c=>c.priority==='critical' && c.state!=='ready')) errors.push('Критическая проверка недоступна')
  if(ready.some(c=>!c.definition)) errors.push('Отсутствует определение сценария')
  if(tools.some(t=>!plan.capabilities.tools.includes(t))) errors.push('Есть неподдерживаемые операции')
  if(plan.kind==='probe' && tools.some(t=>!readOnly.has(t))) errors.push('Для пробы разрешено только чтение')
  for (const c of ready) {
    if (!c.definition) continue
    const {fault_rules,assertions}=c.definition
    if (fault_rules.some(f=>!plan.capabilities.faults.includes(String(f.fault_type)))) errors.push(c.key+' · Сбой не поддерживается средой')
    if (assertions.some(a=>!plan.capabilities.rules.includes(String(a.rule_id)))) errors.push(c.key+' · Правило не поддерживается оценщиком')
    if (c.evidence.some(e=>!plan.capabilities.evidence.includes(e))) errors.push(c.key+' · Недоступны требуемые доказательства')
  }
  return {ready,tools,sessions,cost,gaps,errors}
}
export function isolatedEndpoint(value:string){
  try{
    const url=new URL(value)
    return url.protocol==='https:' && !url.username && !url.password && !url.search && !url.hash
  }catch{return false}
}
