#!/usr/bin/env python3
"""Run the whole Poligon stand without Docker.

Needs: PostgreSQL URL of an empty or existing Platform database, and the binaries
nats-server, minio, platform, runner, environment, contract-double (optional) in --bin or PATH.
Everything listens on loopback. Secrets are generated once in the state directory (0600).
Runner and the Intelligence worker accept loopback addresses only, so all processes must
share one host.
"""
import argparse, base64, json, os, secrets, shutil, signal, subprocess, sys, time, urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
PLATFORM = HERE.parent.parent

def arguments():
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    p.add_argument('--database-url', default=os.environ.get('DATABASE_URL'), required='DATABASE_URL' not in os.environ)
    p.add_argument('--state', type=Path, default=HERE/'.state')
    p.add_argument('--bin', type=Path, help='directory with the binaries; PATH is used when absent')
    p.add_argument('--intelligence', type=Path, default=PLATFORM.parent/'intelligence', help='Intelligence source directory')
    p.add_argument('--python', default=sys.executable, help='Python with the Intelligence dependencies')
    p.add_argument('--origin', default='http://localhost:8080')
    p.add_argument('--double', action='store_true', help='start contract-double instead of the unpublished services')
    return p.parse_args()

def secret_values(state):
    path = state/'secrets.json'
    if path.exists():
        return json.loads(path.read_text())
    names = ['PLATFORM', 'RUNNER', 'INTELLIGENCE', 'ENVIRONMENT', 'NATS_PLATFORM', 'NATS_RUNNER', 'NATS_INTELLIGENCE', 'S3', 'GATEWAY', 'METRICS']
    values = {n: secrets.token_urlsafe(32) for n in names}
    values['MASTER'] = base64.b64encode(secrets.token_bytes(32)).decode()
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w') as f:
        json.dump(values, f)
    return values

def main():
    a = arguments()
    a.state.mkdir(mode=0o700, parents=True, exist_ok=True)
    s = secret_values(a.state)
    def binary(name):
        path = (a.bin/name) if a.bin else shutil.which(name)
        if not path or not Path(path).exists():
            sys.exit(f'{name} was not found')
        return str(path)
    base = {k: v for k, v in os.environ.items() if k in ('PATH', 'HOME', 'LANG', 'TMPDIR')}
    base['NO_PROXY'] = '127.0.0.1,localhost'
    platform = dict(base, APP_ENV='local', HTTP_ADDR='127.0.0.1:8080', GRPC_ADDR='127.0.0.1:9090', PUBLIC_ORIGIN=a.origin,
        AUTH_MODE=os.environ.get('AUTH_MODE', ''), DATABASE_URL=a.database_url, CREDENTIAL_MASTER_KEY=s['MASTER'],
        NATS_URL='nats://127.0.0.1:4222', NATS_USER='platform', NATS_PASSWORD=s['NATS_PLATFORM'],
        S3_ENDPOINT='localhost:9000', S3_PUBLIC_ENDPOINT='localhost:9000', S3_ACCESS_KEY='poligon-platform', S3_SECRET_KEY=s['S3'], S3_BUCKET='poligon-evidence',
        RUNNER_SERVICE_TOKEN=s['RUNNER'], ENVIRONMENT_SERVICE_TOKEN=s['ENVIRONMENT'], INTELLIGENCE_SERVICE_TOKEN=s['INTELLIGENCE'], PLATFORM_SERVICE_TOKEN=s['PLATFORM'],
        VALIDATOR_WIRE_MODE='struct-proposal', ENVIRONMENT_GRPC_ADDR='127.0.0.1:9091', INTELLIGENCE_GRPC_ADDR='127.0.0.1:9092',
        AGENT_ALLOWED_HOSTS='127.0.0.1,localhost', ALLOW_PRIVATE_AGENTS='true', METRICS_TOKEN=s['METRICS'],
        # Intelligence accepts only the first Environment version until it is updated.
        TESTER_ENVIRONMENT_VERSION_ID=os.environ.get('TESTER_ENVIRONMENT_VERSION_ID', 'a0000000-0000-4000-8000-000000000001'),
        FEATURE_ACCOUNTS='true', FEATURE_PLANNING='true', FEATURE_PROBES='true', FEATURE_PLAN_RUNS='true', FEATURE_COMMERCE='true',
        GATEWAY_ADDR='127.0.0.1:8090', DELIVERY_PUBLIC_URL='http://127.0.0.1:8090', DELIVERY_GATEWAY_TOKEN=s['GATEWAY'])
    for name in os.environ:
        if name.startswith(('SMTP_', 'SMS_')):
            platform[name] = os.environ[name]
    for name in ('TESTER_GRPC_ADDR', 'CONNECTION_GRPC_ADDR', 'DELIVERY_GRPC_ADDR'):
        platform[name] = '127.0.0.1:9095' if a.double else os.environ.get(name, '')
    config = (PLATFORM/'deploy/nats.conf').read_text().replace('port: 4222', 'listen: "127.0.0.1:4222"').replace('http: 8222', 'http: "127.0.0.1:8222"')
    config = config.replace('store_dir: /data', 'store_dir: '+json.dumps(str(a.state/'nats')))
    (a.state/'nats.conf').write_text(config)
    broker = dict(base, NATS_PLATFORM_PASSWORD=s['NATS_PLATFORM'], NATS_RUNNER_PASSWORD=s['NATS_RUNNER'], NATS_INTELLIGENCE_PASSWORD=s['NATS_INTELLIGENCE'])
    python = dict(base, PYTHONPATH=str(a.intelligence/'src'), PYTHONUNBUFFERED='1')

    running = []
    def start(name, args, env):
        log = open(a.state/f'{name}.log', 'w', encoding='utf-8')
        running.append((name, subprocess.Popen(args, env=env, stdout=log, stderr=log, cwd=a.state)))
    def alive():
        for name, process in running:
            if process.poll() is not None:
                raise RuntimeError(f'{name} stopped; see {a.state/(name+".log")}')
    def wait(url):
        until = time.monotonic()+40
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        while True:
            alive()
            try:
                with opener.open(url, timeout=2) as r:
                    if r.status == 200: return
            except OSError:
                pass
            if time.monotonic() > until: raise RuntimeError(f'{url} is not ready')
            time.sleep(0.2)
    def stop(*_): raise KeyboardInterrupt
    signal.signal(signal.SIGTERM, stop)
    try:
        start('nats', [binary('nats-server'), '-c', str(a.state/'nats.conf')], broker)
        start('minio', [binary('minio'), 'server', str(a.state/'s3'), '--address', '127.0.0.1:9000', '--console-address', '127.0.0.1:9001'], dict(base, MINIO_ROOT_USER='poligon-platform', MINIO_ROOT_PASSWORD=s['S3']))
        wait('http://127.0.0.1:9000/minio/health/ready')
        for step in ('migrate', 'seed', 'seed-integration', 'prepare-storage'):
            subprocess.run([binary('platform'), step], env=platform, check=True, timeout=60)
        start('environment', [binary('environment')], dict(base, ENVIRONMENT_MODE='integration', ENVIRONMENT_HTTP_ADDR='127.0.0.1:8081', ENVIRONMENT_GRPC_ADDR='127.0.0.1:9091', ENVIRONMENT_CONTROL_ADDR='127.0.0.1:9090',
            ENVIRONMENT_CONTROL_TOKEN=s['ENVIRONMENT'], PLATFORM_SERVICE_TOKEN=s['PLATFORM'], RUNNER_SERVICE_TOKEN=s['RUNNER'], ENVIRONMENT_LEDGER_DIR=str(a.state/'environment')))
        start('intelligence-rpc', [a.python, '-m', 'poligon_intelligence.cli', 'serve', '--profile', 'integration'], dict(python, INTELLIGENCE_BIND='127.0.0.1:9092', INTELLIGENCE_DB=str(a.state/'simulator.sqlite3'), PLATFORM_SERVICE_TOKEN=s['PLATFORM'], RUNNER_SERVICE_TOKEN=s['RUNNER']))
        if a.double:
            start('contract-double', [binary('contract-double')], dict(base, PLATFORM_SERVICE_TOKEN=s['PLATFORM'], DELIVERY_GATEWAY_TOKEN=s['GATEWAY']))
        start('platform', [binary('platform'), 'serve'], platform)
        wait('http://127.0.0.1:8080/readyz')
        start('intelligence-worker', [a.python, '-m', 'poligon_intelligence.cli', 'worker'], dict(python, INTELLIGENCE_CONTROL_ADDR='127.0.0.1:9090', INTELLIGENCE_CONTROL_TOKEN=s['INTELLIGENCE'], INTELLIGENCE_NATS_URL='nats://127.0.0.1:4222',
            INTELLIGENCE_NATS_PASSWORD=s['NATS_INTELLIGENCE'], INTELLIGENCE_ARTIFACT_HOSTS='localhost:9000', INTELLIGENCE_WORKER_DB=str(a.state/'worker.sqlite3')))
        (a.state/'runner').mkdir(exist_ok=True)
        start('runner', [binary('runner')], dict(base, RUNNER_MODE='local', RUNNER_NATS_URL='nats://127.0.0.1:4222', RUNNER_NATS_USER='runner', RUNNER_NATS_PASSWORD=s['NATS_RUNNER'], RUNNER_CONTROL_ADDR='127.0.0.1:9090', RUNNER_CONTROL_TOKEN=s['RUNNER'],
            RUNNER_ENVIRONMENT_URL='http://127.0.0.1:8081', RUNNER_ENVIRONMENT_GRPC_ADDR='127.0.0.1:9091', RUNNER_ENVIRONMENT_TOKEN=s['RUNNER'], RUNNER_INTELLIGENCE_GRPC_ADDR='127.0.0.1:9092', RUNNER_INTELLIGENCE_TOKEN=s['RUNNER'],
            RUNNER_UPLOAD_HOSTS='localhost:9000', RUNNER_AGENT_HOSTS='127.0.0.1,localhost', RUNNER_HTTP_JSON_PROPOSAL='true', RUNNER_TEMP_DIR=str(a.state/'runner')))
        wait('http://127.0.0.1:8091/readyz')
        print('Stand is ready: http://127.0.0.1:8080, logs in', a.state, flush=True)
        while True:
            alive()
            time.sleep(1)
    except KeyboardInterrupt:
        pass
    finally:
        for _, process in reversed(running):
            if process.poll() is None: process.terminate()
        for _, process in reversed(running):
            try: process.wait(25)
            except subprocess.TimeoutExpired: process.kill()

if __name__ == '__main__':
    main()
