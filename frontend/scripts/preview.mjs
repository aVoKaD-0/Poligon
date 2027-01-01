import { build } from 'vite'
import { mkdirSync, writeFileSync } from 'node:fs'
import { dirname } from 'node:path'

const destination=process.argv[2] || 'dist/Poligon-2.2-demo.html'
const output=await build({
  mode:'offline',
  build:{write:false,assetsInlineLimit:Infinity,cssCodeSplit:false,
    rolldownOptions:{input:'scripts/demo.jsx',output:{format:'iife'}}}
})
const files=[output].flat().flatMap(result=>result.output)
const js=files.find(f=>f.type==='chunk')?.code
const css=files.find(f=>f.fileName.endsWith('.css'))?.source
if(!js || !css || files.length!==2)throw Error('Expected one script and one stylesheet')
mkdirSync(dirname(destination),{recursive:true})
writeFileSync(destination,`<!doctype html><html lang="ru"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; form-action 'none'; base-uri 'none'">
<title>Полигон 2.2 · Учебный пример</title><style>${css}</style></head>
<body><div id="root"></div><script>${js.replace(/<\/script/gi,'<\\/script')}</script></body></html>`)
console.log(destination)
