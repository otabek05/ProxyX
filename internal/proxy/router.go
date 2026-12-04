package proxy

import (
	"ProxyX/internal/common"
	"fmt"
	"sort"
	"time"

	wsProxy "github.com/yeqown/fasthttp-reverse-proxy/v2"

	"github.com/valyala/fasthttp"
)

// defaultMaxBodySize is the request body limit when neither the route, the
// domain nor the global config sets one (nginx's client_max_body_size default).
const defaultMaxBodySize = common.MiB

type routeInfo struct {
	loadBalancer  *LoadBalancer
	rateLimiter   *RateLimiter
	routeConfig   *common.RouteConfig
	wsProxy       *wsProxy.WSReverseProxy // Websocket routes only
	upstream      upstreamOptions         // ReverseProxy routes only
	staticHandler fasthttp.RequestHandler // Static routes with a root only
	maxBodySize   int64
	vhost         *vhost
}

// vhost holds the domain-wide settings shared by all routes of one domain.
type vhost struct {
	routes           []*routeInfo
	blockHiddenFiles bool
	gzip             bool
}

// configureProxy builds the initial router and stores it. It panics on a bad
// configuration at startup (preserving the original fail-fast behavior).
func (p *ProxyServer) configureProxy() {
	handler, stop, err := p.buildRouter(p.config)
	if err != nil {
		panic(err)
	}
	p.routerStop = stop
	p.router.Store(handler)
	p.configCount.Store(int32(len(p.config)))
}

// buildRouter builds a request handler for the given configs. Unlike the
// startup path it returns an error instead of panicking, so a reload triggered
// at runtime can fail safely and keep the previous router.
//
// Closing the returned channel stops the static-file cache cleaners of this
// router; Reload does that once a newer router has replaced it.
func (p *ProxyServer) buildRouter(configs []common.ServerConfig) (handler fasthttp.RequestHandler, stop chan struct{}, err error) {
	servers := make(map[string]*vhost)
	stop = make(chan struct{})
	defer func() {
		if err != nil {
			close(stop)
		}
	}()

	for _, server := range configs {
		if server.Spec.Domain == "" {
			return nil, stop, fmt.Errorf("a configuration is missing its domain")
		}

		vh := &vhost{
			blockHiddenFiles: server.Spec.BlockHiddenFiles,
			gzip:             server.Spec.Gzip,
		}

		rlCfg := p.rateLimitFor(&server)
		rl := NewRateLimiter(rlCfg.Requests, time.Duration(rlCfg.WindowSeconds)*time.Second)
		for i := range server.Spec.Routes {
			route := server.Spec.Routes[i]
			if route.Type == "" {
				route.Type = common.RouteReverseProxy
			}

			ri := &routeInfo{
				rateLimiter: rl,
				routeConfig: &route,
				maxBodySize: p.maxBodySizeFor(&server, &route),
				vhost:       vh,
			}

			switch route.Type {
			case common.RouteReverseProxy:
				if route.ReverseProxy == nil {
					return nil, stop, fmt.Errorf("%s route %s: missing reverseProxy", server.Spec.Domain, route.Path)
				}
				lb, err := NewLoadBalancer(route.ReverseProxy.Servers, p.proxyConfig)
				if err != nil {
					return nil, stop, err
				}
				ri.loadBalancer = lb
				ri.upstream = upstreamOptionsFor(route.ReverseProxy)
			case common.RouteWebsocket:
				if route.Websocket == nil {
					return nil, stop, fmt.Errorf("%s route %s: missing websocket", server.Spec.Domain, route.Path)
				}
				ws, err := newWsProxyInstance(route.Websocket.URL)
				if err != nil {
					return nil, stop, fmt.Errorf("%s route %s: websocket proxy: %w", server.Spec.Domain, route.Path, err)
				}
				ri.wsProxy = ws
			case common.RouteStatic:
				if route.Static != nil && route.Static.Root != "" {
					h, err := newStaticHandler(&route, stop)
					if err != nil {
						return nil, stop, fmt.Errorf("%s route %s: %w", server.Spec.Domain, route.Path, err)
					}
					ri.staticHandler = h
				}
			}

			vh.routes = append(vh.routes, ri)
		}

		sort.SliceStable(vh.routes, func(i, j int) bool {
			return len(vh.routes[i].routeConfig.Path) > len(vh.routes[j].routeConfig.Path)
		})

		servers[server.Spec.Domain] = vh
	}

	return func(ctx *fasthttp.RequestCtx) {
		p.handleRequest(ctx, servers)
	}, stop, nil
}

// maxBodySizeFor resolves the request body limit: route, then domain, then the
// global config, then 1M.
func (p *ProxyServer) maxBodySizeFor(server *common.ServerConfig, route *common.RouteConfig) int64 {
	switch {
	case route.MaxBodySize > 0:
		return int64(route.MaxBodySize)
	case server.Spec.MaxBodySize > 0:
		return int64(server.Spec.MaxBodySize)
	case p.proxyConfig != nil && p.proxyConfig.MaxBodySize > 0:
		return int64(p.proxyConfig.MaxBodySize)
	}
	return int64(defaultMaxBodySize)
}

// rateLimitFor resolves the rate limit for a server: its own spec wins, else the
// global default from config.yaml, else a hardcoded safe fallback. This also
// guards against a nil per-domain rate limit (a config applied without one).
func (p *ProxyServer) rateLimitFor(server *common.ServerConfig) common.RateLimitConfig {
	if server.Spec.RateLimit != nil {
		return *server.Spec.RateLimit
	}
	if p.proxyConfig != nil && p.proxyConfig.RateLimit != nil {
		return *p.proxyConfig.RateLimit
	}
	return common.RateLimitConfig{Requests: 1200, WindowSeconds: 1}
}
