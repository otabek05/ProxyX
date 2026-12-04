package proxy

import (
	"ProxyX/internal/common"
	"strings"

	"github.com/valyala/fasthttp"
)

func (p *ProxyServer) handleRequest(ctx *fasthttp.RequestCtx, servers map[string]*vhost) {
	host := string(ctx.Host())
	path := string(ctx.Path())

	vh, ok := servers[host]
	if !ok {
		ServeDefault(ctx)
		return
	}

	if vh.blockHiddenFiles && isHiddenPath(path) {
		ctx.SetStatusCode(fasthttp.StatusForbidden)
		ctx.SetBodyString("403 Forbidden")
		return
	}

	matched := findMatchingRoute(vh.routes, path)
	if matched == nil {
		ServeError(ctx)
		return
	}

	// Use the bare client IP (no port) so rate-limit buckets and whitelist
	// matching are keyed per client, not per connection.
	ip := ctx.RemoteIP().String()

	bypassRateLimit := false
	if p.whitelist != nil && !p.whitelist.Empty() {
		listed := p.whitelist.Contains(ip)
		switch p.whitelist.Mode() {
		case common.WhitelistAllow:
			if !listed {
				ctx.SetStatusCode(fasthttp.StatusForbidden)
				ctx.SetBodyString("403 Forbidden")
				return
			}
		case common.WhitelistBypass:
			bypassRateLimit = listed
		}
	}

	if !bypassRateLimit && !matched.rateLimiter.Allow(ip) {
		ctx.SetStatusCode(fasthttp.StatusTooManyRequests)
		ctx.SetBodyString("429 Too Many Requests")
		return
	}

	// A declared body over the limit is refused before anything is read. A
	// chunked body has no declared size; the reverse proxy enforces the limit
	// while streaming it (see limitedBody).
	if cl := ctx.Request.Header.ContentLength(); cl > 0 && int64(cl) > matched.maxBodySize {
		serveTooLarge(ctx)
		return
	}

	switch matched.routeConfig.Type {
	case common.RouteReverseProxy:
		p.reverseProxyxHandler(ctx, matched)
	case common.RouteStatic:
		staticRouteHandler(ctx, matched)
	case common.RouteWebsocket:
		// The connection is hijacked; response headers no longer apply.
		websocketProxyHandler(ctx, matched)
		return
	default:
		ServeError(ctx)
	}

	for k, v := range matched.routeConfig.Headers {
		ctx.Response.Header.Set(k, v)
	}
	if vh.gzip {
		maybeGzip(ctx)
	}
}

// serveTooLarge answers 413 and closes the connection, since the unread body
// would otherwise have to be drained before the next request.
func serveTooLarge(ctx *fasthttp.RequestCtx) {
	ctx.Response.Reset()
	ctx.SetStatusCode(fasthttp.StatusRequestEntityTooLarge)
	ctx.SetBodyString("413 Request Entity Too Large")
	ctx.SetConnectionClose()
}

// isHiddenPath reports whether any path segment starts with ".", ignoring
// /.well-known/ (ACME challenges, security.txt, ...).
func isHiddenPath(path string) bool {
	for _, seg := range strings.Split(path, "/") {
		if strings.HasPrefix(seg, ".") && seg != ".well-known" {
			return true
		}
	}
	return false
}

func findMatchingRoute(routes []*routeInfo, path string) *routeInfo {
	for _, rt := range routes {
		routePrefix := rt.routeConfig.Path

		if strings.HasSuffix(routePrefix, "/**") {
			base := strings.TrimSuffix(routePrefix, "/**")
			if path == base || strings.HasPrefix(path, base+"/") {
				return rt
			}
			continue
		}

		normalizedRoute := strings.TrimSuffix(routePrefix, "/")
		normalizedPath := strings.TrimSuffix(path, "/")
		if normalizedPath == normalizedRoute || normalizedRoute == "" {
			return rt
		}
	}

	return nil
}

// routeBase returns the literal prefix of a route path: "/public/**" -> "/public".
func routeBase(routePath string) string {
	return strings.TrimSuffix(strings.TrimSuffix(routePath, "/**"), "/")
}
