package proxy

import (
	"ProxyX/internal/common"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"sync/atomic"
	"time"

	"github.com/valyala/fasthttp"
)

const (
	defaultUpstreamTimeout = 60 * time.Second
	defaultConnectTimeout  = 10 * time.Second

	// bufferedResponseLimit: backend responses with a declared length up to
	// this size are read fully (so they can be gzipped); larger ones and those
	// without a length (chunked, SSE) are streamed to the client as they arrive.
	bufferedResponseLimit = 1 << 20
)

// upstreamOptions are the per-route settings for talking to backends.
type upstreamOptions struct {
	timeout        time.Duration
	connectTimeout time.Duration
	preserveHost   bool
}

func upstreamOptionsFor(spec *common.ReverseProxySpec) upstreamOptions {
	o := upstreamOptions{
		timeout:        defaultUpstreamTimeout,
		connectTimeout: defaultConnectTimeout,
		preserveHost:   spec.PreserveHost,
	}
	if spec.Timeout > 0 {
		o.timeout = spec.Timeout
	}
	if spec.ConnectTimeout > 0 {
		o.connectTimeout = spec.ConnectTimeout
	}
	return o
}

// errBodyTooLarge is returned by limitedBody once a streamed request body
// passes the route's maxBodySize.
var errBodyTooLarge = errors.New("request body too large")

func (p *ProxyServer) reverseProxyxHandler(ctx *fasthttp.RequestCtx, matched *routeInfo) {
	target := matched.loadBalancer.Next()
	if target == nil {
		ServeError(ctx)
		return
	}
	opts := matched.upstream
	client := p.upstreamClient(target, opts)

	req := fasthttp.AcquireRequest()
	defer fasthttp.ReleaseRequest(req)

	// Copy headers only: the body is streamed below, never buffered whole.
	ctx.Request.Header.CopyTo(&req.Header)
	req.SetRequestURIBytes(ctx.Request.Header.RequestURI())
	req.URI().SetScheme(target.Scheme)
	req.URI().SetHost(target.Host)
	req.UseHostHeader = opts.preserveHost

	appendXForwardedFor(ctx, req)
	req.Header.Set("X-Real-IP", ctx.RemoteIP().String())
	req.Header.Set("X-Forwarded-Host", string(ctx.Host()))
	if ctx.IsTLS() {
		req.Header.Set("X-Forwarded-Proto", "https")
	} else {
		req.Header.Set("X-Forwarded-Proto", "http")
	}

	if cl := ctx.Request.Header.ContentLength(); cl != 0 {
		if stream := ctx.RequestBodyStream(); stream != nil {
			req.SetBodyStream(&limitedBody{
				r:       stream,
				counter: &p.bytesIn,
				conn:    ctx.Conn(),
				timeout: opts.timeout,
				limit:   matched.maxBodySize,
			}, cl)
		} else {
			req.SetBody(ctx.Request.Body())
		}
	}

	resp := fasthttp.AcquireResponse()
	if err := client.Do(req, resp); err != nil {
		fasthttp.ReleaseResponse(resp)
		switch {
		case errors.Is(err, errBodyTooLarge):
			serveTooLarge(ctx)
		case isTimeout(err):
			ServeError(ctx)
			ctx.SetStatusCode(fasthttp.StatusGatewayTimeout)
		default:
			ServeError(ctx)
			ctx.SetStatusCode(fasthttp.StatusBadGateway)
		}
		return
	}

	resp.Header.CopyTo(&ctx.Response.Header)

	// Bodies with a declared length up to bufferedResponseLimit were read in
	// full by the client; copy them (Body also releases the backend conn).
	// Anything else is streamed. resp.BodyStream is always a wrapper here, so
	// the declared length is what tells the two apart.
	cl := resp.Header.ContentLength()
	if resp.BodyStream() == nil || (cl >= 0 && cl <= bufferedResponseLimit) {
		ctx.Response.SetBody(resp.Body())
		fasthttp.ReleaseResponse(resp)
		return
	}
	if cl < 0 {
		cl = -1 // chunked or read-until-close: re-chunk to the client
	}
	// Chunked bodies are flushed chunk by chunk, so SSE reaches the client as
	// each event arrives.
	ctx.Response.SetBodyStream(&upstreamBody{
		r:       resp.BodyStream(),
		resp:    resp,
		conn:    ctx.Conn(),
		timeout: opts.timeout,
		counter: &p.bytesOut,
	}, cl)
}

func isTimeout(err error) bool {
	if errors.Is(err, fasthttp.ErrTimeout) || errors.Is(err, fasthttp.ErrDialTimeout) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// upstreamClient returns the shared connection pool for a backend and timeout
// combination.
func (p *ProxyServer) upstreamClient(target *url.URL, o upstreamOptions) *fasthttp.HostClient {
	key := target.Scheme + "://" + target.Host + "|" + o.timeout.String() + "|" + o.connectTimeout.String()
	if c, ok := p.proxies.Load(key); ok {
		return c.(*fasthttp.HostClient)
	}
	c, _ := p.proxies.LoadOrStore(key, newUpstreamClient(target, o))
	return c.(*fasthttp.HostClient)
}

func newUpstreamClient(target *url.URL, o upstreamOptions) *fasthttp.HostClient {
	isTLS := target.Scheme == "https"

	c := &fasthttp.HostClient{
		Addr:                          fasthttp.AddMissingPort(target.Host, isTLS),
		IsTLS:                         isTLS,
		MaxConns:                      8192,
		MaxIdleConnDuration:           10 * time.Second,
		DisableHeaderNamesNormalizing: true,
		DisablePathNormalizing:        true,
		NoDefaultUserAgentHeader:      true,
		StreamResponseBody:            true,
		MaxResponseBodySize:           bufferedResponseLimit,
		// No overall Read/WriteTimeout: the idle timeout below is applied to
		// every read and write instead, so long streams survive while data
		// keeps moving.
		Dial: func(addr string) (net.Conn, error) {
			conn, err := fasthttp.DialTimeout(addr, o.connectTimeout)
			if err != nil {
				return nil, err
			}
			return &idleTimeoutConn{Conn: conn, timeout: o.timeout}, nil
		},
	}

	if isTLS {
		c.TLSConfig = &tls.Config{
			MinVersion:         tls.VersionTLS12,
			ClientSessionCache: tls.NewLRUClientSessionCache(16384),
		}
	}

	return c
}

// idleTimeoutConn fails a read or write that makes no progress for timeout
// (nginx proxy_read_timeout / proxy_send_timeout semantics).
type idleTimeoutConn struct {
	net.Conn
	timeout time.Duration
}

func (c *idleTimeoutConn) Read(b []byte) (int, error) {
	if c.timeout > 0 {
		_ = c.Conn.SetReadDeadline(time.Now().Add(c.timeout))
	}
	return c.Conn.Read(b)
}

func (c *idleTimeoutConn) Write(b []byte) (int, error) {
	if c.timeout > 0 {
		_ = c.Conn.SetWriteDeadline(time.Now().Add(c.timeout))
	}
	return c.Conn.Write(b)
}

// limitedBody streams the client's request body to the backend. It enforces
// the route's size limit (needed for chunked uploads, whose size is not
// declared up front) and keeps extending the client connection's read
// deadline, so a large upload is not cut off by the server's readTimeout.
type limitedBody struct {
	r       io.Reader
	conn    net.Conn
	timeout time.Duration
	limit   int64
	n       int64
	counter *atomic.Int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.conn != nil && b.timeout > 0 {
		_ = b.conn.SetReadDeadline(time.Now().Add(b.timeout))
	}
	n, err := b.r.Read(p)
	b.n += int64(n)
	b.counter.Add(int64(n))
	if b.limit > 0 && b.n > b.limit {
		return n, errBodyTooLarge
	}
	return n, err
}

// upstreamBody streams the backend's response to the client. It extends the
// client connection's write deadline on every chunk (so the server's
// writeTimeout does not cut long streams), and on Close returns the backend
// connection to the pool.
type upstreamBody struct {
	r       io.Reader
	resp    *fasthttp.Response
	conn    net.Conn
	timeout time.Duration
	counter *atomic.Int64
}

func (b *upstreamBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.counter.Add(int64(n))
	if n > 0 && b.conn != nil && b.timeout > 0 {
		_ = b.conn.SetWriteDeadline(time.Now().Add(b.timeout))
	}
	return n, err
}

func (b *upstreamBody) Close() error {
	err := b.resp.CloseBodyStream()
	fasthttp.ReleaseResponse(b.resp)
	return err
}

func appendXForwardedFor(ctx *fasthttp.RequestCtx, req *fasthttp.Request) {
	ip := ctx.RemoteIP().String()
	if prior := req.Header.Peek("X-Forwarded-For"); len(prior) > 0 {
		req.Header.SetBytesV("X-Forwarded-For",
			append(append(append([]byte{}, prior...), ", "...), ip...))
		return
	}
	req.Header.Set("X-Forwarded-For", ip)
}
