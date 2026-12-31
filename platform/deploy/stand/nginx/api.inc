# Shared by both profiles. Query strings are not logged: they may carry login codes.
root /usr/share/nginx/html;
client_max_body_size 5m;
add_header X-Content-Type-Options nosniff always;
add_header Referrer-Policy no-referrer always;

location / { try_files $uri /index.html; }

location /api/ {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header Connection "";
    proxy_read_timeout 60s;
}
# Server-sent events must not be buffered.
location ~ ^/api/v1/projects/[^/]+/runs/[^/]+/stream$ {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header Connection "";
    proxy_buffering off;
    proxy_cache off;
    proxy_read_timeout 1h;
}
# API of delivered agents, authorized by client keys.
location /agents/ {
    proxy_pass http://127.0.0.1:8090/;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_read_timeout 60s;
}
