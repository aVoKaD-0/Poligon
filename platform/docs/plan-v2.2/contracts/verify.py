"""Run with python verify.py from any directory. No API or network calls."""
import json,re,subprocess,sys,tempfile
from pathlib import Path
from jsonschema import Draft202012Validator as Validator,FormatChecker,ValidationError
from openapi_spec_validator import validate
root=Path(__file__).parent.resolve()
def read(p):return json.loads((root/p).read_text(encoding="utf-8"))
def valid(d,x):
 v=Validator(d,format_checker=FormatChecker())
 v.validate(x)
for name in ['platform.target.json','agent.delivery.json','v1/platform.v1.json','v1/platform.email-local.json']:
 doc=read(name)
 validate(doc)
 ids=[op['operationId'] for path in doc['paths'].values() for op in path.values() if 'operationId' in op]
 assert len(ids)==len(set(ids))
 print(name,len(ids),'operations')
d=read('platform.target.json')
def schema(name):return {'components':d['components'],'$ref':'#/components/schemas/'+name}
nats=read('nats.schema.json')
Validator.check_schema(nats)
for f in root.glob('examples/*.json'):
 data=read(f)
 if f.stem=='initial-orders':s=read('initial-orders.schema.json')
 elif f.stem=='fixed-assessment':s=read('v1/assessment.json')
 elif f.stem.startswith("agent."):s=read(f.stem+".schema.json")
 elif '.' in f.stem:s=nats
 else:s=schema(f.stem)
 valid(s,data)
print('Examples OK')
for f in ['v1/scenario-integration.v1.json']:
 valid(read('v1/scenario.json'),read(f))
for s,x in [(nats,dict(read('examples/session.execute.json'),producer='runner')),(schema('Budget'),{}),(schema('PasswordRegisterInput'),dict(nickname='test',password='example-password-only',phone='+79990000000',email='a@example.org'))]:
 try:valid(s,x)
 except ValidationError:continue
 raise AssertionError('Invalid input accepted')
with tempfile.TemporaryDirectory() as tmp:
 for base,patterns in [(root,['tester.proto','delivery.proto']),(root/'v1',['poligon/*/v1/*.proto'])]:
  files=[str(f.relative_to(base)) for glob in patterns for f in base.glob(glob)]
  subprocess.run([sys.executable,'-m','grpc_tools.protoc','-I.','--descriptor_set_out='+tmp+'/check.pb']+files,cwd=base,check=True)
print('Invalid examples rejected, Protobuf OK')
import hashlib
for f in root.glob('*.schema.json'):
 Validator.check_schema(read(f))
for f in root.glob('examples/*.json'):
 if f.stem.startswith(('session.','evaluation.')):
  event=read(f)
  assert event['type']==f.stem+'.v1'
  payload=event['payload']
  for key in ['manifest','assessment']:
   if key+'_ref' in payload:
    assert payload[key+'_ref']['sha256']==payload[key+'_sha256']
assert hashlib.sha256((root/'examples/fixed-assessment.json').read_bytes()).hexdigest()==read('examples/evaluation.completed.json')['payload']['assessment_sha256']
assert len(list((root/'v1').glob('poligon/*/v1/*.proto')))==3
for op in ['AnalyzeBrief','ProposeProbes','RefineProfile','GeneratePlan','ValidatePlan','ExplainFindings']:
 assert 'rpc '+op+'(' in (root/'tester.proto').read_text()
 for suffix in ('Input','Output'):
  assert (root/'examples'/(op+suffix+'.json')).is_file()
for f in root.parent.glob('*.md'):
 raw=f.read_text(encoding="utf-8")
 for rel in re.findall(r'\]\(([^)]+\.md)\)',raw):
  if not rel.startswith('https://'): assert (f.parent/rel).is_file()
 for block in re.findall(r'```json\n(.*?)\n```',raw,re.S):
  x=json.loads(block)
  if 'brief' in x and 'limits' in x:
   valid({'components':d['components'],**d['paths']['/api/v1/projects/{project_id}/tester/analyze']['post']['requestBody']['content']['application/json']['schema']},x)
  if 'job_id' in x:valid(schema('TesterJob'),x)
  if 'scenario_version_ids' in x:valid(schema('RunInput'),x)
  if 'definition' in x:valid(schema('AgentVersionInput'),x)
  if 'action' in x:valid(read('agent.'+('reply' if 'reply' in x else 'request')+'.schema.json'),x)
print('Cross-checks OK')
