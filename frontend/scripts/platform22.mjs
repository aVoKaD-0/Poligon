import { readFileSync, writeFileSync } from 'node:fs'
import { createHash } from 'node:crypto'

const raw = readFileSync(process.argv[2])
const spec = JSON.parse(raw)
function type(s) {
  if (!s) return 'void'
  if (s.$ref) return s.$ref.split('/').pop()
  if ('const' in s) return JSON.stringify(s.const)
  if (s.enum) return s.enum.map(x => JSON.stringify(x)).join(' | ')
  if (s.anyOf || s.oneOf) return (s.anyOf ?? s.oneOf).map(type).join(' | ')
  if (s.type === 'array') return 'Array<' + type(s.items) + '>'
  if (s.properties) return '{ ' + Object.entries(s.properties).map(([k, v]) =>
    k + (s.required?.includes(k) ? '' : '?') + ': ' + type(v)).join('; ') + ' }'
  if (s.type === 'object') return 'Record<string, ' + (typeof s.additionalProperties === 'object' ? type(s.additionalProperties) : 'unknown') + '>'
  return s.type === 'integer' ? 'number' : s.type ?? 'unknown'
}
const output = ['// Generated from platform.target.json · ' + createHash('sha256').update(raw).digest('hex')]
for (const [name, schema] of Object.entries(spec.components.schemas)) output.push('export type ' + name + ' = ' + type(schema))
const routes = []
output.push('export interface Operations {')
const json = obj => obj?.content?.['application/json']?.schema
for (const [path, methods] of Object.entries(spec.paths)) {
  for (const [method, op] of Object.entries(methods)) {
    const headers = op.parameters?.filter(p => p.in === 'header').map(p => p.name) ?? []
    const responses = Object.entries(op.responses).filter(([k]) => k.startsWith('2')).map(([,r]) => type(json(r)))
    output.push('  ' + op.operationId + ': { body: ' + type(json(op.requestBody)) + '; result: ' + (responses.join(' | ') || 'void') + ' }')
    routes.push('  ' + op.operationId + ': ' + JSON.stringify([method.toUpperCase(),path,headers]) + ',')
  }
}
output.push('}', 'export const routes = {', ...routes, '} as const', '')
writeFileSync('src/v22/platform.ts', output.join('\n'))
