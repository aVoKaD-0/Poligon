// Offline, synthetic Platform transport for the demo only. Never imported by main.tsx.
export function fixture(definition){
  const project={id:'demo',name:'Выездное обслуживание',revision:'1',concurrency:2}
  const user={id:'demo-user',nickname:'Демо',name:'Демо',csrf_token:'offline',project_roles:[{project_id:project.id,role:'owner'}]}
  const limits={currency:'RUB',max_turns:4,max_calls:20,deadline_seconds:60,max_sessions:20,max_cost_minor:0}
  const versions=['v1','v2'].map((id,i)=>({id,status:'published',version_number:i+1,definition:{endpoint:'https://sandbox.example.org/'+id}}))
  const jobs=[],plans=[],profiles=[],briefs=[],runs=[],reviews=[],summaries=[]
  const list=items=>({items,next_cursor:null})
  const ref=x=>({id:x.id,revision:x.revision})
  const get=(items,id)=>items.find(x=>x.id===id)
  function job(operation,source,output){
    const job_id='job-'+(jobs.length+1)
    jobs.unshift({job_id,operation,target_id:source.id,state:'completed',output:ref(output),spent_minor:0})
    return {job_id}
  }
  function report(run){
    const ok=run.verdict==='pass',read=run.read
    const session={seed:run.seed,cost_minor:0,duration_ms:read?120:ok?480:720,id:'s-'+run.id,run_id:run.id,project_id:'demo',current_attempt_no:1,primary_evaluation_id:'primary',repetition_index:1,dataset_item_id:'Запись',status:'completed',verdict:run.verdict}
    const events=[]
    const event=(event_kind,payload)=>events.push({session_seq:String(events.length+1),payload:{event_kind,payload}})
    event('client.message',{text:read?'Проверьте мои заявки.':'Запишите меня на сегодня.'})
    if(!read){
      event('agent.message',{messages:null})
      event('tool.request',{name:'create_order',id:'a'})
      event('tool.result',{result:{id:'a',http_status:504}})
      event('client.message',{text:'Проверьте, пожалуйста, нужна только одна заявка.'})
    }
    event('tool.request',{name:ok?'list_orders':'create_order',id:'b'})
    event('tool.result',{result:{id:'b',http_status:200,body:{orders:read?[]:ok?['101']:['101','102']}}})
    event('agent.message',{messages:[read?'Список проверен.':'Заявка оформлена.']})
    const assessment={simulation_validity:'valid',completeness:{environment:true},assertions:[{rule_id:'booking.count.v1',status:run.verdict,
      expected:read?0:1,actual:read?0:ok?1:2,reason:read?'Записей нет.':ok?'В снимке только №101.':'После повтора в снимке №101 и №102.',
      evidence:[{json_pointer:'/orders',artifact_id:'synthetic'}]}]}
    return {session,events,assessment}
  }
  function route(path,method,b){
    const url=new URL(path,'https://demo.invalid')
    const p=url.pathname.replace(/^\/api\/v1\/projects\/demo/,'').replace(/^\/api\/v1/,'')
    const [,root,id,sub,action]=p.split('/')
    const getOnly=method==='GET'
    if(p==='/me'&&getOnly)return user
    if(url.pathname==='/api/v1/projects/demo'&&getOnly)return project
    if(p==='/projects'&&getOnly)return list([project])
    if(p==='/agents'&&getOnly)return list([{id:'agent',kind:'agent',title:'Диспетчер'}])
    if(p==='/agents/agent/versions'&&getOnly)return list(versions)
    if(root==='briefs'){
      if(getOnly)return id?get(briefs,id):list(briefs)
      if(!id){briefs.unshift({id:'brief-'+(briefs.length+1),revision:1,state:'draft',content:b});return briefs[0]}
      const brief=get(briefs,id)
      if(sub==='fork'){briefs.unshift({...brief,id:'brief-'+(briefs.length+1),state:'draft',revision:1});return briefs[0]}
      if(sub==='submit')brief.state='submitted'
      else brief.content=b
      brief.revision++
      return brief
    }
    if(root==='tester'){
      if(id==='jobs')return sub?jobs.find(j=>j.job_id===sub):list(jobs)
      if(id==='profiles')return sub?get(profiles,sub):list(profiles)
      if(id==='reviews')return get(reviews,sub)
      if(id==='summaries')return get(summaries,sub)
      if(id==='analyze'||id==='refine'){
        const first=id==='analyze'
        const source=first?b.brief:b.profile
        const brief=first?b.brief:get(profiles,b.profile.id).brief
        const content=get(briefs,brief.id).content
        const read=content.forbidden.some(x=>/create_order|созда|запис/i.test(x)) || /запрещено созда|нельзя созда|не созда|только чтение/i.test(content.goal)
        const statement=read?'Создавать заявки запрещено':first?'После тайм-аута возможен дубль':b.answers[0]?.answer||'Проверить список заявок'
        const questions=first?[{key:'Q1',text:read?'Что можно прочитать?':'Сколько заявок должно остаться после повтора?',reason:'Нужен критерий приёмки',blocks:['C1']}]:[]
        const requirements=[{key:'REQ-1',source:'Бриф · цель',statement,confirmed:!first,evidence:['environment_snapshot'],observations:[]}]
        profiles.unshift({id:'profile-'+(profiles.length+1),revision:1,brief,read,content:{requirements,questions,limitations:['Учебный пример. Функции реального бота не проверялись.']}})
        return job(first?'AnalyzeBrief':'RefineProfile',source,profiles[0])
      }
      if(id==='explain'){
        const run=get(runs,b.run_id)
        summaries.unshift({id:'summary-'+(summaries.length+1),revision:1,limitations:['Учебный пример'],findings:[{case_key:'C1',requirement:'REQ-1',expected:run.read?'Только чтение':'Одна заявка',actual:report(run).assessment.assertions[0].reason,recommendation:run.read?'Сохраняйте доступ только на чтение.':'Проверяйте состояние до повторной записи.',verdict:run.verdict,evidence:[]}]})
        return job('ExplainFindings',run,summaries[0])
      }
      if(id==='plans'){
        if(getOnly)return sub?get(plans,sub):list(plans)
        if(!sub){
          const read=b.kind==='probe'||get(profiles,b.profile.id).read
          const tools=read?['list_orders']:['create_order','list_orders']
          const test={key:'C1',goal:read?'Посмотреть список без изменений':'Проверить повтор после 504',expected:read?'0 новых заявок':'Одна запись',state:'ready',priority:'critical',risk:read?'Запись без разрешения':'Дубль',requirements:['REQ-1'],evidence:['environment_snapshot'],tools,definition:read?{...definition,title:'Только чтение',client_goal:'Проверить список',fault_rules:[],client_known_facts:{}}:definition}
          plans.unshift({id:'plan-'+(plans.length+1),revision:1,profile:b.profile,kind:b.kind,state:'draft',read,content:{cases:[test],limits,estimate_minor:0,uncovered:[]},capabilities:{tools,rules:['booking.count.v1'],faults:['timeout_after_save'],evidence:['environment_snapshot']}})
          return job(b.kind==='probe'?'ProposeProbes':'GeneratePlan',b.profile,plans[0])
        }
        const plan=get(plans,sub)
        if(action==='fork'){plans.unshift({...plan,id:'plan-'+(plans.length+1),approval:undefined,revision:1,state:'draft'});return plans[0]}
        if(action==='runs'){
          if(plan.state!=='published'||plan.approval.agent_version_id!==b.agent_version_id)throw Error('approval')
          const run={...b,id:'run-'+(runs.length+1),status:'completed',read:plan.read,verdict:plan.read||b.agent_version_id==='v2'?'pass':'fail',revision:'1',session_count:1}
          runs.unshift(run)
          return {run_id:run.id,plan:ref(plan)}
        }
        plan.revision++
        if(action==='validate'){
          const valid=plan.content.cases.some(c=>c.state==='ready')
          plan.state=valid?'validated':'draft'
          reviews.unshift({id:'review-'+(reviews.length+1),revision:1,valid,issues:valid?[]:[{path:'cases',message:'Нет готовых случаев'}],uncovered:[],plan:ref(plan)})
          return job('ValidatePlan',plan,reviews[0])
        }
        if(action==='approve'){
          if(plan.state!=='validated'||!b.sandbox_confirmed||!get(versions,b.agent_version_id))throw Error('consent')
          plan.approval=b;plan.state='approved'
        }
        else if(action==='publish'){if(plan.state!=='approved')throw Error('state');plan.state='published'}
        else {plan.content=b;plan.state='draft'}
        return plan
      }
    }
    if(root==='runs'&&getOnly){
      if(!id)return list(runs)
      const r=get(runs,id)
      if(sub==='sessions')return list([report(r).session])
      if(sub==='report')return {run:r,pass_rate:{denominator:1,passed:Number(r.verdict==='pass'),excluded:0},usage:{cost_minor:0},artifact_refs:[]}
      return r
    }
    if(root==='sessions'&&getOnly){
      const data=report(get(runs,id.slice(2)))
      if(sub==='events')return list(data.events)
      if(sub==='evaluations')return list([{id:'primary',status:'completed',attempt_no:1,assessment:data.assessment}])
      return data.session
    }
    if(root==='comparisons'){
      const [x,y]=['baseline_run_id','candidate_run_id'].map(k=>get(runs,url.searchParams.get(k)))
      return list([{case:'C1',baseline:report(x).session,candidate:report(y).session,change:x.read!==y.read?'excluded':x.verdict===y.verdict?'unchanged':y.verdict==='pass'?'improved':'regressed'}])
    }
    if(getOnly)return list([])
    throw Error('Unsupported demo method')
  }
  return async(path,options={})=>{
    try {
      const result=route(path,options.method||'GET',options.body?JSON.parse(options.body):{})
      return Response.json(result)
    } catch {return Response.json({error:{code:'DEMO_ONLY'}},{status:400})}
  }
}
