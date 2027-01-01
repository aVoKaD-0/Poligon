export function object(x:unknown):Record<string,unknown>{
  return x && typeof x==='object' && !Array.isArray(x)? x as Record<string,unknown> : {}
}

export function lines(input:unknown) {
  const {text,messages}=object(input)
  const values=Array.isArray(messages)?messages:[messages]
  const clean=values.flatMap(value=>{
    const s=typeof value==='string'?value:object(value).text
    return typeof s==='string' && s.trim() ? [s.trim()] : []
  })
  return clean.length ? clean : typeof text==='string' && text.trim() ? [text.trim()] : []
}

export function entry(row:Record<string,unknown>) {
  const wrapper=object(row.payload)
  const event=wrapper.event_kind?wrapper:row
  const kind=String(event.event_kind || 'Событие')
  const payload=object(event.payload)
  const isText=kind==='client.message'||kind==='agent.message'
  return {kind,isText,text:isText?lines(payload):[],payload,seq:String(row.session_seq??event.session_seq??'—')}
}

export function classify(change:string,before:Record<string,unknown>|null,after:Record<string,unknown>|null){
  if(change==='excluded'||change==='missing'||!before||!after)
    return !before && after && change!=='excluded'?'Новый случай':'Несопоставимо'
  if (['seed','dataset_item_id','repetition_index'].some(k=>before[k]!=null && after[k]!=null && before[k]!==after[k])) return 'Несопоставимо'
  if(!['pass','fail'].includes(String(before.verdict)) || !['pass','fail'].includes(String(after.verdict))) return 'Несопоставимо'
  if(change==='improved')return before.verdict==='fail' && after.verdict==='pass'?'Исправлено':'Несопоставимо'
  if(change==='regressed')return before.verdict==='pass' && after.verdict==='fail'?'Ухудшение':'Несопоставимо'
  return after.verdict==='fail'?'Ошибка осталась':'Без изменений'
}
