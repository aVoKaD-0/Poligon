#!/usr/bin/env python3
"""Check stage 3 with exact published providers; no Runner or evaluation worker substitutes."""
import argparse,io,json,os,secrets,socket,subprocess,sys,tarfile,tempfile,time
from pathlib import Path
ROOT=Path(__file__).resolve().parent.parent

def run(args,**kwargs):return subprocess.run(args,check=True,**kwargs)
def free_address():
 with socket.socket() as s:s.bind(('127.0.0.1',0));return '127.0.0.1:'+str(s.getsockname()[1])
def wait_for(address,process):
 host,port=address.split(':');deadline=time.monotonic()+30
 while time.monotonic()<deadline:
  if process.poll() is not None:raise RuntimeError('provider exited; inspect the log in the verification directory')
  try:
   with socket.create_connection((host,int(port)),timeout=.2):return
  except OSError:time.sleep(.1)
 raise TimeoutError('provider did not open '+address)
def heads(repo):
 return {name.removeprefix('refs/heads/'):sha for sha,name in (x.split() for x in subprocess.check_output(['git','-C',str(repo),'ls-remote','--heads','origin'],text=True).splitlines())}
def check_heads(repo,dependencies):
 current=heads(repo)
 for source in dependencies:
  if current.get(source['branch'])!=source['commit']:raise RuntimeError('provider branch moved; review and repin '+source['branch'])

def main():
 parser=argparse.ArgumentParser();parser.add_argument('--repository',type=Path,default=ROOT.parent);parser.add_argument('--python',default='python3.12');parser.add_argument('--install-python-deps',action='store_true');parser.add_argument('--work-dir',type=Path);parser.add_argument('--minio-binary',type=Path,help='optional pinned native MinIO; never used as a fake');parser.add_argument('--run',default='.',help='Go test name pattern; default runs the full suite');args=parser.parse_args()
 lock=json.loads((ROOT/'contracts/upstream.lock.json').read_text());check_heads(args.repository,lock['dependencies'])
 work=args.work_dir or Path(tempfile.mkdtemp(prefix='poligon-platform-providers-'));work.mkdir(mode=0o700,parents=True,exist_ok=True);work.chmod(0o700)
 catalog=json.loads((ROOT/'contracts/catalog/integration.v1.json').read_text());versions={v['kind']:v['id'] for v in catalog['versions']}
 for source in lock['dependencies']:
  raw=subprocess.check_output(['git','-C',str(args.repository),'archive',source['commit'],source['component']])
  with tarfile.open(fileobj=io.BytesIO(raw)) as archive:archive.extractall(work,filter='data')
 python=args.python
 if args.install_python_deps:
  run([python,'-m','venv',str(work/'venv')]);python=str(work/'venv'/('Scripts/python.exe' if os.name=='nt' else 'bin/python'))
  run([python,'-m','pip','install','-r',str(work/'intelligence/requirements.lock')])
 process_env=os.environ.copy();process_env.setdefault('GOCACHE',str(work/'gocache'));environment_binary=work/('environment.exe' if os.name=='nt' else 'environment-server')
 run(['go','build','-o',str(environment_binary),'./cmd/server'],cwd=work/'environment',env=process_env)
 test_env=os.environ.copy()
 for key in ['TEST_PLATFORM_SERVICE_TOKEN','TEST_RUNNER_SERVICE_TOKEN','TEST_ENVIRONMENT_SERVICE_TOKEN','TEST_INTELLIGENCE_SERVICE_TOKEN']:test_env.setdefault(key,secrets.token_urlsafe(32))
 for key in ['TEST_ENVIRONMENT_GRPC_ADDR','TEST_INTELLIGENCE_GRPC_ADDR','TEST_PLATFORM_CONTROL_ADDR']:test_env[key]=free_address()
 test_env['TEST_ENVIRONMENT_HTTP_ADDR']='http://'+free_address()
 for required in ['TEST_DATABASE_URL','TEST_S3_ENDPOINT','TEST_S3_ACCESS_KEY','TEST_S3_SECRET_KEY','TEST_NATS_URL']:
  if not test_env.get(required):raise RuntimeError(required+' is required; see docs/integration-stage3.md')
 # Provider processes receive service credentials, never DB/S3/root credentials.
 base={k:v for k,v in os.environ.items() if k in {'PATH','HOME','LANG','TMPDIR','SYSTEMROOT','WINDIR','SSL_CERT_FILE'}}
 env={**base,'ENVIRONMENT_MODE':'integration','ENVIRONMENT_HTTP_ADDR':test_env['TEST_ENVIRONMENT_HTTP_ADDR'].removeprefix('http://'),'ENVIRONMENT_GRPC_ADDR':test_env['TEST_ENVIRONMENT_GRPC_ADDR'],'ENVIRONMENT_CONTROL_ADDR':test_env['TEST_PLATFORM_CONTROL_ADDR'],'PLATFORM_SERVICE_TOKEN':test_env['TEST_PLATFORM_SERVICE_TOKEN'],'RUNNER_SERVICE_TOKEN':test_env['TEST_RUNNER_SERVICE_TOKEN'],'ENVIRONMENT_CONTROL_TOKEN':test_env['TEST_ENVIRONMENT_SERVICE_TOKEN']}
 intel={**base,'PYTHONPATH':str(work/'intelligence/src'),'INTELLIGENCE_PROFILE':'integration','INTELLIGENCE_BIND':test_env['TEST_INTELLIGENCE_GRPC_ADDR'],'INTELLIGENCE_DB':str(work/'intelligence.sqlite3'),'PLATFORM_SERVICE_TOKEN':test_env['TEST_PLATFORM_SERVICE_TOKEN'],'RUNNER_SERVICE_TOKEN':test_env['TEST_RUNNER_SERVICE_TOKEN'],'INTELLIGENCE_SIMULATOR_VERSION_ID':versions['simulator'],'INTELLIGENCE_EVALUATOR_VERSION_ID':versions['evaluator']}
 processes=[];logs=[]
 try:
  if args.minio_binary:
   log=(work/'minio.log').open('wb');logs.append(log)
   minio_env={**base,'MINIO_ROOT_USER':test_env['TEST_S3_ACCESS_KEY'],'MINIO_ROOT_PASSWORD':test_env['TEST_S3_SECRET_KEY'],'MINIO_BROWSER':'off'}
   process=subprocess.Popen([str(args.minio_binary),'server','--address',test_env['TEST_S3_ENDPOINT'],str(work/'objects')],env=minio_env,stdout=log,stderr=subprocess.STDOUT);processes.append(process);wait_for(test_env['TEST_S3_ENDPOINT'],process)
  provider_processes=[]
  for name,command,config in [('environment',[str(environment_binary)],env),('intelligence',[python,'-m','poligon_intelligence.cli','serve','--profile','integration'],intel)]:
   log=(work/(name+'.log')).open('wb');logs.append(log);process=subprocess.Popen(command,env=config,stdout=log,stderr=subprocess.STDOUT);processes.append(process);provider_processes.append(process)
  wait_for(env['ENVIRONMENT_GRPC_ADDR'],provider_processes[0]);wait_for(intel['INTELLIGENCE_BIND'],provider_processes[1]);test_env.setdefault('GOCACHE',str(work/'gocache'))
  with (work/'checks.jsonl').open('wb') as output:
   result=subprocess.run(['go','test','-race','-count=1','-json','-run',args.run,'./...'],cwd=ROOT,env=test_env,stdout=output,stderr=subprocess.STDOUT)
  events=[]
  for line in (work/'checks.jsonl').read_text().splitlines():
   try:events.append(json.loads(line))
   except json.JSONDecodeError:pass
  report={'dependencies':[{k:s[k] for k in ('component','branch','commit')} for s in lock['dependencies']],'passed_top_level_tests':[e['Test'] for e in events if e.get('Action')=='pass' and e.get('Test') and '/' not in e['Test']],'failed':[e.get('Test',e.get('Package')) for e in events if e.get('Action')=='fail'],'skipped':[e.get('Test') for e in events if e.get('Action')=='skip' and e.get('Test')],'exit_code':result.returncode,'mode':'real provider RPC and object storage; harness acts as Runner/evaluator, not shared end-to-end execution'}
  (work/'verification.json').write_text(json.dumps(report,indent=2)+'\n')
  print(json.dumps({'verification_directory':str(work),'passed_tests':len(report['passed_top_level_tests']),'failed':report['failed'],'skipped':report['skipped']}))
  if result.returncode:raise RuntimeError('provider verification failed; see checks.jsonl')
  check_heads(args.repository,lock['dependencies'])
 finally:
  for process in processes:process.terminate()
  for process in processes:
   try:process.wait(timeout=5)
   except subprocess.TimeoutExpired:process.kill();process.wait()
  for log in logs:log.close()
if __name__=='__main__':main()
