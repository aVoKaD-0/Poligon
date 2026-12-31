#!/usr/bin/env python3
"""End-to-end check of a running local stand (run.py --double or Compose demo profile).

A brief becomes an approved plan, real Runner, Environment and Intelligence execute it for
two agents, and the report must separate the duplicate order (fail) from the fixed agent (pass).
"""
import argparse, http.cookiejar, json, sys, time, urllib.error, urllib.request, uuid

class Client:
    def __init__(self, origin):
        self.origin, self.csrf = origin, ''
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(self.jar))
    def call(self, method, path, body=None, match=None, expect=None):
        headers = {'Origin': self.origin, 'X-CSRF-Token': self.csrf, 'Idempotency-Key': str(uuid.uuid4())}
        if match: headers['If-Match'] = f'"{match}"'
        data = None
        if body is not None:
            data, headers['Content-Type'] = json.dumps(body).encode(), 'application/json'
        request = urllib.request.Request(self.origin+'/api/v1'+path, data=data, headers=headers, method=method)
        try:
            with self.opener.open(request, timeout=20) as r: status, raw = r.status, r.read()
        except urllib.error.HTTPError as e:
            status, raw = e.code, e.read()
        if (expect and status != expect) or (not expect and status >= 400):
            sys.exit(f'{method} {path}: HTTP {status} {raw.decode()[:600]}')
        return json.loads(raw) if raw else {}
    def login(self):
        class Stay(urllib.request.HTTPRedirectHandler):
            def redirect_request(self, *args): return None
        try:
            urllib.request.build_opener(urllib.request.ProxyHandler({}), Stay, urllib.request.HTTPCookieProcessor(self.jar)).open(self.origin+'/api/v1/auth/login', timeout=10)
        except urllib.error.HTTPError as e:
            if e.code != 302: raise
        self.csrf = self.call('GET', '/me')['csrf_token']

def until(read, done, seconds):
    limit = time.monotonic()+seconds
    while True:
        value = read()
        if done(value): return value
        if time.monotonic() > limit: sys.exit('timed out: '+json.dumps(value, ensure_ascii=False)[:600])
        time.sleep(0.5)

def main():
    p = argparse.ArgumentParser()
    p.add_argument('--origin', default='http://localhost:8080')
    p.add_argument('--agent', default='http://127.0.0.1:9096/agent')
    p.add_argument('--buggy-agent', default='http://127.0.0.1:9096/agent-buggy')
    a = p.parse_args()
    c = Client(a.origin)
    c.login()
    project = '/projects/'+c.call('POST', '/projects', {'name': 'Smoke '+time.strftime('%H:%M:%S')})['id']
    def agent(title, endpoint):
        resource = c.call('POST', project+'/agents', {'title': title})
        base = f"{project}/agents/{resource['id']}/versions"
        version = c.call('POST', base, {'definition': {'schema_version': 1, 'adapter': 'http-json-v1', 'endpoint': endpoint}})
        c.call('POST', f"{base}/{version['id']}/publish", match=1)
        return resource['id'], version['id']
    limits = {'currency': 'RUB', 'max_cost_minor': 10000, 'max_turns': 4, 'max_calls': 20, 'max_sessions': 1, 'deadline_seconds': 60}
    def job(started):
        v = until(lambda: c.call('GET', f"{project}/tester/jobs/{started['job_id']}"), lambda v: v['state'] not in ('queued', 'running'), 60)
        if v['state'] != 'completed': sys.exit('job failed: '+json.dumps(v, ensure_ascii=False))
        return v['output']['id']
    resource, fixed = agent('Fixed', a.agent)
    _, buggy = agent('Buggy', a.buggy_agent)
    check = c.call('POST', f'{project}/agents/{resource}/versions/{fixed}/check', {'sandbox_confirmed': True}, expect=202)
    check = until(lambda: c.call('GET', f"{project}/connection-checks/{check['id']}"), lambda v: v['state'] in ('passed', 'failed'), 30)
    print('connection check:', check['state'])
    brief = c.call('POST', project+'/briefs', {'goal': 'После повторной просьбы нужна одна заявка', 'language': 'ru', 'allowed': ['create_order', 'list_orders'], 'forbidden': ['cancel_order'], 'success': ['Одна новая заявка'], 'sources': [], 'agent_version_id': fixed})
    c.call('POST', f"{project}/briefs/{brief['id']}/submit", match=1)
    options = {'limits': limits, 'allow_external_model': False}
    profile = job(c.call('POST', project+'/tester/analyze', {'brief': {'id': brief['id'], 'revision': 1}, **options}))
    plan = job(c.call('POST', project+'/tester/plans', {'profile': {'id': profile, 'revision': 1}, 'kind': 'test', **options}))
    verdicts, runs = {}, []
    for name, version in (('fixed', fixed), ('buggy', buggy)):
        if name == 'buggy': plan = c.call('POST', f'{project}/tester/plans/{plan}/fork', match=1)['id']
        path = f'{project}/tester/plans/{plan}'
        review = c.call('GET', f"{project}/tester/reviews/{job(c.call('POST', path+'/validate', match=1))}")
        if not review['valid']: sys.exit('plan rejected: '+json.dumps(review['issues'], ensure_ascii=False))
        c.call('POST', path+'/approve', {'agent_version_id': version, 'allowed_tools': ['create_order', 'list_orders'], 'approved_cost_minor': 10000, 'accepted_gaps': [], 'sandbox_confirmed': True}, match=1)
        published = c.call('POST', path+'/publish', match=1)
        run = c.call('POST', path+'/runs', {'agent_version_id': version, 'repeats': 1, 'seed': 7, 'concurrency': 1, **({'baseline_run_id': runs[0]} if runs else {})}, match=1)['run_id']
        runs.append(run)
        result = until(lambda: c.call('GET', f'{project}/runs/{run}'), lambda v: v['status'] in ('completed', 'failed', 'cancelled'), 150)
        verdicts[name] = result['verdict']
        print(f"{name}: {result['status']}/{result['verdict']}, scenario {published['scenario_version_ids'][0]}")
        if result['status'] != 'completed':
            print(json.dumps(c.call('GET', f'{project}/runs/{run}/sessions')['items'], ensure_ascii=False, indent=1))
    changes = c.call('GET', f'{project}/comparisons?baseline_run_id={runs[0]}&candidate_run_id={runs[1]}')['items']
    print('comparison:', [x['change'] for x in changes])
    job(c.call('POST', project+'/tester/explain', {'run_id': runs[1], 'baseline_run_id': runs[0], **options}))
    if verdicts != {'fixed': 'pass', 'buggy': 'fail'}: sys.exit('unexpected verdicts')
    print('OK')

if __name__ == '__main__':
    main()
