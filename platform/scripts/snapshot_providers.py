#!/usr/bin/env python3
"""Snapshot published transport contracts from exact Git blobs; never checkout peers."""
import argparse,hashlib,json,subprocess
from pathlib import Path
ROOT=Path(__file__).resolve().parent.parent
PROVIDERS={
 'environment':{'branch':'Environment','commit':'dd89ab16af83b719a28d393bfcd46d75f4fa12c2','paths':[
  'contracts/proto/poligon/environment/v1/environment.proto','contracts/proto/poligon/control/v1/control.proto',
  'contracts/schemas/finalization.json','contracts/fixtures/snapshot.json','contracts/fixtures/audit.ndjson',
  'contracts/fixtures/validate-request.json','contracts/fixtures/validate-response.json',
  'contracts/fixtures/capabilities-request.json','contracts/fixtures/capabilities-response.json',
  'contracts/fixtures/open-request.json','contracts/fixtures/open-response.json',
  'contracts/fixtures/finalize-request.json','contracts/fixtures/finalize-response.json']},
 'intelligence':{'branch':'feature/ml-intelligence','commit':'c16819d0823e792049fa24958414e4f6e6139f43','paths':[
  'contracts/proto/poligon/intelligence/v1/intelligence.proto','contracts/proto/poligon/control/v1/control.proto',
  'contracts/capabilities.v1.json','contracts/schemas/Scenario.json','contracts/schemas/SessionMaterials.json',
  'contracts/fixtures/integration/validate-request.json','contracts/fixtures/integration/validate-response.json',
  'contracts/fixtures/integration/validate-error-response.json','contracts/fixtures/integration/auth-errors.json',
  'contracts/fixtures/integration/capabilities-simulator-response.json',
  'contracts/fixtures/integration/capabilities-evaluator-response.json']}}
def main():
 parser=argparse.ArgumentParser();parser.add_argument('--repository',default=str(ROOT.parent));args=parser.parse_args()
 lock={'schema_version':1,'source_hash_method':'SHA-256 of exact git show <commit>:<path> blob bytes; no text normalization','dependencies':[]}
 for component,source in PROVIDERS.items():
  contracts=[]
  for relative in source['paths']:
   path=component+'/'+relative
   raw=subprocess.check_output(['git','-C',args.repository,'show',source['commit']+':'+path])
   target=ROOT/'contracts/upstream'/path;target.parent.mkdir(parents=True,exist_ok=True);target.write_bytes(raw)
   contracts.append({'path':path,'snapshot_path':str(target.relative_to(ROOT)),'sha256':hashlib.sha256(raw).hexdigest()})
  lock['dependencies'].append({'component':component,'repository':'https://github.com/aVoKaD-0/Poligon','branch':source['branch'],'commit':source['commit'],'contracts':contracts})
 (ROOT/'contracts/upstream.lock.json').write_text(json.dumps(lock,indent=2)+'\n')
 print('Pinned Environment '+PROVIDERS['environment']['commit']+' and Intelligence '+PROVIDERS['intelligence']['commit'])
if __name__=='__main__':main()
