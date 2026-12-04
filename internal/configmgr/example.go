package configmgr

// ServerExample is a sample per-domain server configuration, printed by
// `proxyx config example` and offered by the web UI editor.
const ServerExample = `# ProxyX server configuration — save as <name>.yaml, then:
#   sudo proxyx config apply <name>.yaml
apiVersion: proxyx.io/v1
kind: ProxyConfig
metadata:
  name: my-app          # unique name; becomes <name>.yaml in /etc/proxyx/conf.d
  namespace: default
spec:
  domain: example.com

  # Optional TLS. Omit to serve plain HTTP on :80.
  tls:
    certFile: /etc/letsencrypt/live/example.com/fullchain.pem
    keyFile: /etc/letsencrypt/live/example.com/privkey.pem

  # Optional per-domain rate limit (per client IP). Omit to use the global
  # default from /etc/proxyx/config/config.yaml.
  rateLimit:
    requests: 100
    windowSeconds: 1

  # Optional: largest accepted request body (default: global maxBodySize, else 1M).
  maxBodySize: 20M
  # Optional: 403 for hidden paths such as /.env or /.git/ (except /.well-known/).
  blockHiddenFiles: true
  # Optional: gzip text responses from backends.
  gzip: true

  routes:
    # Reverse proxy (round-robin load balancing across servers)
    - name: api
      path: /api/**
      type: ReverseProxy
      reverseProxy:
        servers:
          - url: http://127.0.0.1:8080
          - url: http://127.0.0.1:8081
        timeout: 60s          # idle timeout talking to the backend (default 60s)
        preserveHost: true    # forward the client's Host header

    # Static file serving
    - name: assets
      path: /static/**
      type: Static
      static:
        root: /var/www/example.com
        spaFallback: false    # missing file -> 404 instead of index.html
      headers:
        Cache-Control: "public, max-age=31536000, immutable"

    # Shared folder at a sub-path with a file list (nginx alias + autoindex)
    - name: files
      path: /files/**
      type: Static
      static:
        root: /srv/share
        stripPrefix: true     # /files/a.txt -> /srv/share/a.txt
        listing: true

    # WebSocket passthrough
    - name: realtime
      path: /ws/**
      type: Websocket
      websocket:
        url: ws://127.0.0.1:9000
`

// GlobalExample is a sample global config.yaml, printed by
// `proxyx config example --global`.
const GlobalExample = `# ProxyX global configuration — /etc/proxyx/config/config.yaml
# Applies to the whole proxy. Created with defaults on first run; edit and
# restart ProxyX to take effect ( sudo proxyx restart ).
http:
  readTimeout: 3s
  readHeaderTimeout: 2s
  writeTimeout: 5s
  idleTimeout: 15s
  maxHeaderBytes: 1048576
https:
  readTimeout: 5s
  readHeaderTimeout: 3s
  writeTimeout: 10s
  idleTimeout: 30s
  maxHeaderBytes: 1048576
healthCheck:
  enabled: true
  path: /health
  interval: 10s
certbot:
  email: you@example.com

# Default request body limit for any domain/route that sets none (default 1M).
maxBodySize: 10M

# Default rate limit for any domain whose own spec sets no rateLimit.
rateLimit:
  requests: 1200
  windowSeconds: 1

# Global IP whitelist.
#   mode: bypass  -> listed IPs skip rate limiting; everyone else is served
#   mode: allow   -> only listed IPs may connect; all others get 403
# Entries may be single IPs or CIDR blocks. An empty list disables the whitelist.
whitelist:
  mode: bypass
  ips:
    - 127.0.0.1
    - 10.0.0.0/8

# Browser config panel. Runs inside the proxy service, bound to localhost only.
webPanel:
  enabled: true
  port: 8787
`
