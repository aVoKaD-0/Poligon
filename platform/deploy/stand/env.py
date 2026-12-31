#!/usr/bin/env python3
"""Create deploy/stand/.env with fresh secrets. An existing file is never overwritten."""
import argparse, base64, os, secrets
from pathlib import Path
p = argparse.ArgumentParser(description=__doc__)
p.add_argument('--origin', default='http://localhost:8000', help='address in the browser, for example https://poligon.example.ru')
p.add_argument('--password-auth', action='store_true', help='registration by email or phone; required for a public address')
a = p.parse_args()
https = a.origin.startswith('https://')
token = lambda: secrets.token_urlsafe(32)
v = {
    'COMPOSE_PROFILES': 'https' if https else 'demo',
    'APP_ENV': 'local', 'PUBLIC_ORIGIN': a.origin.rstrip('/'), 'HTTP_ADDR': '127.0.0.1:8080', 'GRPC_ADDR': '127.0.0.1:9090',
    'AUTH_MODE': 'password' if a.password_auth or https else '', 'AUTH_TRUST_PROXY': 'true',
    'POSTGRES_PASSWORD': token(), 'NATS_PLATFORM_PASSWORD': token(), 'NATS_RUNNER_PASSWORD': token(), 'NATS_INTELLIGENCE_PASSWORD': token(),
    'RUNNER_SERVICE_TOKEN': token(), 'ENVIRONMENT_SERVICE_TOKEN': token(), 'INTELLIGENCE_SERVICE_TOKEN': token(), 'PLATFORM_SERVICE_TOKEN': token(),
    'METRICS_TOKEN': token(), 'DELIVERY_GATEWAY_TOKEN': token(), 'CREDENTIAL_MASTER_KEY': base64.b64encode(secrets.token_bytes(32)).decode(),
    'NATS_URL': 'nats://127.0.0.1:4222', 'NATS_USER': 'platform',
    'S3_ENDPOINT': 'localhost:9000', 'S3_PUBLIC_ENDPOINT': 'localhost:9000', 'S3_BUCKET': 'poligon-evidence', 'S3_ACCESS_KEY': 'platform-'+secrets.token_hex(8), 'S3_SECRET_KEY': token(), 'S3_TLS': 'false',
    'VALIDATOR_WIRE_MODE': 'struct-proposal', 'ENVIRONMENT_GRPC_ADDR': '127.0.0.1:9091', 'INTELLIGENCE_GRPC_ADDR': '127.0.0.1:9092',
    'AGENT_ALLOWED_HOSTS': '127.0.0.1,localhost', 'ALLOW_PRIVATE_AGENTS': 'true',
    # Switch to 2b378af7-6084-49e7-8997-914afc1131ae after Intelligence accepts it.
    'TESTER_ENVIRONMENT_VERSION_ID': 'a0000000-0000-4000-8000-000000000001',
    'GATEWAY_ADDR': '127.0.0.1:8090', 'DELIVERY_PUBLIC_URL': a.origin.rstrip('/')+'/agents',
    'SMTP_ADDR': '', 'SMTP_MODE': '', 'SMTP_FROM': '', 'SMTP_USERNAME': '', 'SMTP_PASSWORD': '', 'SMS_GATEWAY_URL': '', 'SMS_GATEWAY_TOKEN': '',
}
for name in ('ACCOUNTS', 'PLANNING', 'PROBES', 'PLAN_RUNS', 'COMMERCE'):
    v['FEATURE_'+name] = 'false' if https else 'true'
for name in ('TESTER', 'CONNECTION', 'DELIVERY'):
    v[name+'_GRPC_ADDR'] = '' if https else '127.0.0.1:9095'
v['DATABASE_URL'] = f"postgres://platform:{v['POSTGRES_PASSWORD']}@127.0.0.1:5432/platform_db?sslmode=disable"
v['NATS_PASSWORD'] = v['NATS_PLATFORM_PASSWORD']
if https:
    v.update(S3_PUBLIC_ENDPOINT='s3.'+a.origin.split('://', 1)[1].rstrip('/'), S3_PUBLIC_TLS='true')
path = Path(__file__).resolve().parent/'.env'
fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
with os.fdopen(fd, 'w') as f: f.write(''.join(f'{k}={x}\n' for k, x in v.items()))
print('Created', path)
