package proxy

import (
	"bytes"

	"github.com/valyala/fasthttp"
)

// gzipMinSize is the smallest body worth compressing.
const gzipMinSize = 256

// maybeGzip compresses a buffered response in place when the client accepts
// gzip and the content is text-like. Streamed responses (SSE, large proxied
// downloads, large static files) and already-encoded bodies are left alone.
func maybeGzip(ctx *fasthttp.RequestCtx) {
	resp := &ctx.Response
	if ctx.IsHead() || ctx.IsBodyStream() || len(resp.Header.ContentEncoding()) > 0 {
		return
	}
	if code := resp.StatusCode(); code < 200 || code == fasthttp.StatusNoContent || code == fasthttp.StatusNotModified {
		return
	}
	if !ctx.Request.Header.HasAcceptEncoding("gzip") {
		return
	}
	body := resp.Body()
	if len(body) < gzipMinSize || !compressibleType(resp.Header.ContentType()) {
		return
	}
	resp.SetBodyRaw(fasthttp.AppendGzipBytes(nil, body))
	resp.Header.SetContentEncoding("gzip")
	resp.Header.Add(fasthttp.HeaderVary, fasthttp.HeaderAcceptEncoding)
}

func compressibleType(ct []byte) bool {
	if i := bytes.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ct = bytes.ToLower(bytes.TrimSpace(ct))
	if bytes.HasPrefix(ct, []byte("text/")) {
		return !bytes.Equal(ct, []byte("text/event-stream"))
	}
	for _, t := range []string{
		"application/json", "application/javascript", "application/xml",
		"application/xhtml+xml", "application/rss+xml", "application/atom+xml",
		"application/manifest+json", "application/ld+json", "image/svg+xml",
	} {
		if bytes.Equal(ct, []byte(t)) {
			return true
		}
	}
	return bytes.HasSuffix(ct, []byte("+json")) || bytes.HasSuffix(ct, []byte("+xml"))
}
