import { createRoot } from 'react-dom/client'
import { Workspace } from '../src/v22/Workspace'
import { fixture } from './demo-api.mjs'
import booking from '../src/v22/booking.json'
import '../src/index.css'

// This entry is bundled separately. Only the synthetic transport is available here.
window.fetch=fixture(booking)
const root=createRoot(document.getElementById('root'))
let visit=0
function render(){
  root.render(<Workspace key={++visit}/>)
  window.scrollTo(0,0)
}
document.addEventListener('click',e=>{
  const a=e.target.closest('a')
  if(!a)return
  e.preventDefault()
  const path=a.getAttribute('href')
  if(path==='#demo')document.getElementById('demo')?.scrollIntoView()
  else if(path?.startsWith('/')){
    if(location.hash==='#'+path)render()
    else location.hash=path
  }
})
window.addEventListener('hashchange',render)
render()
