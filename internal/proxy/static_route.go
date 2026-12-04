package proxy

import (
	"ProxyX/internal/common"
	"os"
	"path/filepath"
	"strings"

	"github.com/valyala/fasthttp"
)

// compressRoot holds the compressed copies fasthttp makes of static files, so
// they are not written next to the originals (where they would clutter shared
// folders).
var compressRoot = filepath.Join(os.TempDir(), "proxyx-compressed")

const spaFallbackKey = "proxyx.spaFallback"

// newStaticHandler builds the file server for one Static route.
func newStaticHandler(route *common.RouteConfig, stop chan struct{}) (fasthttp.RequestHandler, error) {
	cfg := route.Static
	root, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, err
	}
	base := routeBase(route.Path)

	// filePath maps the request to a path inside root.
	filePath := func(ctx *fasthttp.RequestCtx) string {
		if ctx.UserValue(spaFallbackKey) != nil {
			return "/index.html"
		}
		p := string(ctx.Path())
		if cfg.StripPrefix {
			p = strings.TrimPrefix(p, base)
			if !strings.HasPrefix(p, "/") {
				p = "/" + p
			}
		}
		return p
	}

	fallback := cfg.FallbackEnabled()
	var serve fasthttp.RequestHandler
	notFound := func(ctx *fasthttp.RequestCtx) {
		if fallback && ctx.UserValue(spaFallbackKey) == nil {
			ctx.SetUserValue(spaFallbackKey, true)
			serve(ctx)
			return
		}
		ctx.ResetBody()
		ctx.SetStatusCode(fasthttp.StatusNotFound)
		ctx.SetContentType("text/plain; charset=utf-8")
		ctx.SetBodyString("404 Not Found")
	}
	fs := &fasthttp.FS{
		Root:               root,
		IndexNames:         []string{"index.html"},
		GenerateIndexPages: cfg.Listing,
		Compress:           true,
		CompressBrotli:     true,
		CompressRoot:       compressRoot,
		AcceptByteRange:    true,
		CleanStop:          stop,
		PathRewrite:        func(ctx *fasthttp.RequestCtx) []byte { return []byte(filePath(ctx)) },
		PathNotFound:       notFound,
	}
	serve = fs.NewRequestHandler()

	return func(ctx *fasthttp.RequestCtx) {
		full, ok := safeJoin(root, filePath(ctx))
		if !ok {
			ctx.SetStatusCode(fasthttp.StatusNotFound)
			return
		}
		// A directory must be requested with a trailing slash so relative links
		// in its index resolve. Done here rather than by fasthttp, whose
		// redirect would use the stripped path.
		info, err := os.Stat(full)
		if err != nil {
			// Handled here so fasthttp does not log every miss (each SPA
			// route would otherwise add a "cannot open file" line).
			notFound(ctx)
			return
		}
		if info.IsDir() && !strings.HasSuffix(string(ctx.Path()), "/") {
			target := string(ctx.Path()) + "/"
			if q := ctx.URI().QueryString(); len(q) > 0 {
				target += "?" + string(q)
			}
			ctx.Redirect(target, fasthttp.StatusMovedPermanently)
			return
		}
		serve(ctx)
	}, nil
}

func staticRouteHandler(ctx *fasthttp.RequestCtx, matched *routeInfo) {
	if matched.staticHandler == nil {
		ctx.SetStatusCode(fasthttp.StatusOK)
		ctx.SetBodyString("Proxy Homepage")
		return
	}
	matched.staticHandler(ctx)
}

// safeJoin joins reqPath onto root and ensures the result stays within root.
func safeJoin(root, reqPath string) (string, bool) {
	joined := filepath.Join(root, filepath.Clean("/"+reqPath))
	rel, err := filepath.Rel(root, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return joined, true
}
