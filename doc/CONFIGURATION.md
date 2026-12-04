# ProxyX Configuration Guide

This document explains how to configure **ProxyX** using a single YAML file.
All fields are shown in YAML format with inline comments for clarity.

---

## 📄 Full Example Configuration

```yaml
apiVersion: proxyx.io/v1        # Configuration schema version
kind: ProxyConfig               # Resource type

metadata:
  name: local-proxy              # Human-readable configuration name
  namespace: default             # Optional logical grouping

spec:
  domain: localhost              # Domain this configuration applies to

  tls:
    certFile: /path/to/certs/server.crt   # TLS certificate file path
    keyFile:  /path/to/certs/server.key   # TLS private key file path

  rateLimit:
    requests: 1000               # Maximum number of requests allowed in the window
    windowSeconds: 2             # Sliding window size in seconds

  routes:
    - name: api-route             # Route identifier
      path: /api/v1/**            # URL path pattern
      type: ReverseProxy          # Route type
      reverseProxy:
        servers:
          - url: http://127.0.0.1:8080   # Backend server
          - url: http://127.0.0.1:8081   # Backend server

    - name: static-files
      path: /**                   # Match all remaining paths
      type: Static
      static:
        root: /var/www/app        # Directory to serve static files from

    - name: websocket-route
      path: /ws/**                # WebSocket endpoint path
      type: Websocket
      websocket:
        url: ws://127.0.0.1:9000/ws  # WebSocket backend URL

```

## Metadata

```yaml
metadata:
  name: example-name       # Used for identification and CLI operations
  namespace: default       # Logical grouping for multiple configurations

```

* **name** uniquely identifies the configuration within the system.
* **namespace** allows grouping multiple configurations logically.


### Used by CLI commands:

```bash
sudo proxyx config apply <file>
sudo proxyx config delete <name>
proxyx config list
```
---

## 🌐 Domain

```yaml
spec:
  domain: example.com      # Incoming Host header must match this domain
```
* Each domain is isolated.
* Rate limiting and routing are applied per domain.
* Supports hosting multiple domains on the same ProxyX instance.

---

## 🔐 TLS Configuration

```yaml
tls:
  certFile: /path/cert.pem # TLS certificate file
  keyFile: /path/key.pem   # TLS private key file
```
* Enables HTTPS for the domain.
* Centralized TLS management for static, reverse proxy, and WebSocket routes.
* Supports HTTP/2 and secure WebSocket connections.

---

## 🚦 Rate Limiter
```yaml
rateLimit:
  requests: 1000           # Max requests allowed in the window
  windowSeconds: 2         # Time window in seconds
```
* Rate limiting is applied **per domain**, across all routes, keyed by client IP.
* This block is **optional** — a domain without it falls back to the global
  default defined in `config.yaml` (see [Global Configuration](#-global-configuration)).
* Prevents abuse and overload of backend servers.
* Ensures fair resource allocation among clients.

### How it works

* Counts incoming requests for the domain.
* Rejects requests exceeding the limit in the given window.
* Sliding window algorithm is used for accuracy and smooth enforcement.

### Why it is needed

* Protects backends from spikes or malicious traffic.
* Ensures consistent QoS for multiple routes under the same domain.

---

## 📦 Request Body Size, Hidden Files, Gzip

```yaml
spec:
  domain: example.com
  maxBodySize: 20M          # like nginx client_max_body_size (k, M, G or bytes)
  blockHiddenFiles: true    # 403 for /.env, /.git/config, /a/.htpasswd ...
  gzip: true                # compress text responses from backends
```

* **maxBodySize** — largest request body accepted for this domain. A route can
  override it with its own `maxBodySize`. If neither sets one, the global
  `maxBodySize` from `config.yaml` applies, then **1M** (nginx's default).
  Larger requests get **413**. Bodies are streamed to the backend, not held in
  memory, so multi-gigabyte uploads are fine.
* **blockHiddenFiles** — rejects any path with a segment that starts with `.`,
  except `/.well-known/`. The nginx equivalent is
  `location ~ /\. { return 403; }`.
* **gzip** — compresses reverse-proxy responses with a text-like type (HTML,
  CSS, JS, JSON, XML, SVG) when the client accepts gzip, the backend did not
  already compress them, and they have a `Content-Length` of at most 1 MB.
  Streamed responses (SSE, chunked, large downloads) are passed through
  unchanged. Static files are always served compressed (gzip/brotli) when the
  client accepts it, regardless of this setting.

---

## 🧭 Routes

Routes define how requests are processed.

```yaml
routes:
  - name: api-route
    path: /api/**
    type: ReverseProxy
```

### Route Fields

* **name**: Unique route identifier.

* **path**: URL path pattern to match requests.

* **type**: One of `Static`, `ReverseProxy`, or `Websocket`.

* **maxBodySize** *(optional)*: overrides the domain's `maxBodySize` for this route.

* **headers** *(optional)*: response headers set on every response of the
  route, like nginx `add_header`:

  ```yaml
  headers:
    Cache-Control: "public, max-age=31536000, immutable"
  ```


### 📁 Static Route
```yaml
type: Static
static:
  root: /var/www/html      # Filesystem path to serve files from
  stripPrefix: false       # true = nginx "alias" (see below)
  listing: false           # true = directory listing (nginx autoindex)
  spaFallback: true        # false = 404 for missing files
```
* Serves directly from disk, with range requests, caching and gzip/brotli.
* Supports recursive path matching using `/**`.
* **stripPrefix** — by default the full request path is looked up under
  `root` (`/assets/app.js` → `<root>/assets/app.js`, like nginx `root`). With
  `stripPrefix: true` the route's prefix is removed first, like nginx `alias`:
  route `/public/**` with root `/srv/share` serves `/public/a.txt` from
  `/srv/share/a.txt`.
* **listing** — directories without an `index.html` show a file list.
* **spaFallback** — missing files are answered with `<root>/index.html` so
  single-page-app routes work (nginx `try_files $uri $uri/ /index.html`). Turn
  it off for asset folders so a missing file is a real 404.
* A directory requested without a trailing slash is redirected to add one.

### 🔁 Reverse Proxy Route

```yaml
type: ReverseProxy
reverseProxy:
  servers:
    - url: http://localhost:8080  # Backend server
    - url: http://localhost:8081  # Backend server
```

* Forwards HTTP requests to backend servers.
* Round-robin selection among healthy backends.
* Distributes traffic evenly to multiple services.
* Request and response bodies are **streamed**: Server-Sent Events reach the
  client as each event arrives, and big uploads/downloads are not buffered.
* Sends `X-Forwarded-For`, `X-Real-IP`, `X-Forwarded-Host` and
  `X-Forwarded-Proto` to the backend.

Optional settings:

```yaml
reverseProxy:
  servers:
    - url: http://127.0.0.1:8080
  timeout: 900s          # default 60s — nginx proxy_read_timeout / proxy_send_timeout
  connectTimeout: 10s    # default 10s — nginx proxy_connect_timeout
  preserveHost: true     # send the client's Host header (nginx: proxy_set_header Host $host)
```

* **timeout** is an *idle* timeout: the request fails with **504** only if the
  backend sends nothing for that long. A stream that keeps sending data can
  run longer than the timeout.
* Without **preserveHost**, the backend receives its own `host:port` as Host.

---

### 🔌 WebSocket Route
```yaml
type: Websocket
websocket:
  url: ws://localhost:9000/ws     # Persistent WebSocket backend
```

* Proxies WebSocket connections with full duplex streaming.
* A domain can have several WebSocket routes, each with its own backend.
* The request path is forwarded as-is (`/mqtt` → `ws://backend/mqtt`).
* Supports real-time applications like chat or dashboards.
* Bridges TCP streams between client and backend.

---

## 🧠 Route Matching Rules
```yaml
path: /**        # Matches all paths
path: /api/**    # Matches only /api/*
```

* The route with the **longest** `path` is tried first, so `/api/v1/events/**`
  wins over `/api/v1/**`, which wins over `/**` (like nginx `^~` prefixes).
* `path: /mqtt/**` also matches `/mqtt` itself.
* WebSocket routes must explicitly use `type: Websocket`.
* /** wildcard matches all sub-paths.

---

## 🌍 Global Configuration

Per-domain files live in `/etc/proxyx/conf.d/`. ProxyX also has a single
**global** config at `/etc/proxyx/config/config.yaml`, created with sane
defaults on first run. It holds server timeouts, health-check settings, a
default rate limit, and a global IP whitelist.

Print a ready-to-edit copy with:

```bash
proxyx config example --global
```

```yaml
# Default rate limit for any domain whose own spec sets no rateLimit.
rateLimit:
  requests: 1200
  windowSeconds: 1

# Default request body limit for domains/routes that set none (default 1M).
maxBodySize: 10M

# Global IP whitelist.
whitelist:
  mode: bypass        # "bypass" or "allow"
  ips:
    - 127.0.0.1
    - 10.0.0.0/8      # single IPs or CIDR blocks
```

### Default Rate Limit

* Applied to any domain that does **not** define its own `rateLimit`.
* A per-domain `rateLimit` always overrides this default.

### IP Whitelist

The whitelist has two modes:

| Mode | Behavior |
|------|----------|
| `bypass` (default) | Listed IPs/CIDRs skip rate limiting entirely; everyone else is served normally. Good for office IPs, health checkers, monitoring. |
| `allow` | **Only** listed IPs/CIDRs may connect; every other client receives `403 Forbidden`. A hard access gate. |

* Entries may be individual IPs (`203.0.113.7`) or CIDR blocks (`10.0.0.0/8`).
* An **empty** list disables the whitelist (in `allow` mode this means the
  whitelist is treated as off rather than blocking everyone).
* Changes take effect after `sudo proxyx restart`.

> ⚠️ Be careful with `mode: allow` — an incomplete list can lock you (and your
> health checks) out. Include your own address before switching it on.

---

✅ Summary

* YAML-first configuration with inline comments.
* Metadata enables safe lifecycle management via CLI.
* RateLimiter protects domains from overload, with a global default fallback.
* Global IP whitelist supports both rate-limit bypass and hard allow-listing.
* Multiple route types supported: Static, ReverseProxy, WebSocket.
* TLS termination handled per domain.