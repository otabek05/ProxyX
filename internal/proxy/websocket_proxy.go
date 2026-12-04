package proxy

import (
	wsProxy "github.com/yeqown/fasthttp-reverse-proxy/v2"

	"github.com/valyala/fasthttp"
)

// websocketProxyHandler forwards a WebSocket upgrade to the route's backend.
// Each Websocket route owns its proxy, so one domain can have several
// WebSocket routes pointing at different backends.
func websocketProxyHandler(ctx *fasthttp.RequestCtx, matched *routeInfo) {
	if matched.wsProxy == nil {
		ServeError(ctx)
		return
	}
	ctx.Request.Header.Set(wsProxy.DefaultOverrideHeader, string(ctx.Path()))
	matched.wsProxy.ServeHTTP(ctx)
}

func newWsProxyInstance(serverURL string) (*wsProxy.WSReverseProxy, error) {
	return wsProxy.NewWSReverseProxyWith(
		wsProxy.WithURL_OptionWS(serverURL),
		wsProxy.WithDynamicPath_OptionWS(
			true,
			wsProxy.DefaultOverrideHeader,
		),
	)
}
