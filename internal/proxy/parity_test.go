package proxy

import (
	"ProxyX/internal/common"
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/valyala/fasthttp"
	"gopkg.in/yaml.v2"
)

const testHost = "test.local"

// startProxy runs a ProxyServer for cfgs on a real localhost listener, with
// short server timeouts so tests prove per-route settings override them.
func startProxy(t *testing.T, global *common.ProxyConfig, cfgs ...common.ServerConfig) string {
	t.Helper()
	if global == nil {
		global = &common.ProxyConfig{}
	}
	p := NewServer(cfgs, global)
	srv := &fasthttp.Server{
		Handler:                      p.dispatch,
		ReadTimeout:                  time.Second,
		WriteTimeout:                 time.Second,
		MaxRequestBodySize:           requestPrefetchSize,
		StreamRequestBody:            true,
		DisablePreParseMultipartForm: true,
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Shutdown() })
	return "http://" + ln.Addr().String()
}

func server(routes ...common.RouteConfig) common.ServerConfig {
	return common.ServerConfig{
		Metadata: common.Metadata{Name: "t"},
		Spec:     common.ProxySpec{Domain: testHost, Routes: routes},
	}
}

func proxyRoute(path, backend string, mod func(*common.ReverseProxySpec)) common.RouteConfig {
	rp := &common.ReverseProxySpec{Servers: []common.ProxyServer{{URL: backend}}}
	if mod != nil {
		mod(rp)
	}
	return common.RouteConfig{Path: path, Type: common.RouteReverseProxy, ReverseProxy: rp}
}

func do(t *testing.T, method, url string, body io.Reader, hdr map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = testHost
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	tr := &http.Transport{DisableCompression: true}
	c := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func readAll(t *testing.T, r *http.Response) string {
	t.Helper()
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func backend(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		fmt.Fprint(w, "slow-ok")
	})
	mux.HandleFunc("/sse", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		for i := 0; i < 5; i++ {
			fmt.Fprintf(w, "data: %d\n\n", i)
			f.Flush()
			time.Sleep(400 * time.Millisecond)
		}
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		fmt.Fprintf(w, "%d", n)
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(5<<20))
		w.Write(bytes.Repeat([]byte("x"), 5<<20))
	})
	mux.HandleFunc("/info", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "host=%s uri=%s xrealip=%s", r.Host, r.RequestURI, r.Header.Get("X-Real-IP"))
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		page := strings.Repeat("<p>hello</p>", 200)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", fmt.Sprint(len(page)))
		fmt.Fprint(w, page)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func TestTimeoutPerRoute(t *testing.T) {
	be := backend(t)
	url := startProxy(t, nil, server(
		proxyRoute("/slow", be.URL, func(r *common.ReverseProxySpec) { r.Timeout = 3 * time.Second }),
		proxyRoute("/**", be.URL, func(r *common.ReverseProxySpec) { r.Timeout = 300 * time.Millisecond }),
	))

	if got := readAll(t, do(t, "GET", url+"/slow", nil, nil)); got != "slow-ok" {
		t.Fatalf("long-timeout route: got %q", got)
	}
	// Same backend path via the short-timeout catch-all route.
	be2 := do(t, "GET", url+"/x/../slow2", nil, nil) // /slow2 -> 404 at backend, fast
	readAll(t, be2)

	url2 := startProxy(t, nil, server(
		proxyRoute("/**", be.URL, func(r *common.ReverseProxySpec) { r.Timeout = 300 * time.Millisecond }),
	))
	resp := do(t, "GET", url2+"/slow", nil, nil)
	readAll(t, resp)
	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("short timeout: want 504, got %d", resp.StatusCode)
	}
}

func TestSSEStreamsLive(t *testing.T) {
	be := backend(t)
	url := startProxy(t, nil, server(
		proxyRoute("/**", be.URL, func(r *common.ReverseProxySpec) { r.Timeout = 5 * time.Second }),
	))

	start := time.Now()
	resp := do(t, "GET", url+"/sse", nil, nil)
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	first, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if first != "data: 0\n" {
		t.Fatalf("first line %q", first)
	}
	if d := time.Since(start); d > 700*time.Millisecond {
		t.Fatalf("first event arrived after %v: response was buffered", d)
	}
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("stream cut (server writeTimeout is 1s, stream lasts 2s): %v", err)
	}
	if !strings.Contains(string(rest), "data: 4") {
		t.Fatalf("missing last event: %q", rest)
	}
}

// expectRefused accepts a 413 or a reset connection: the proxy answers 413 and
// closes while the client may still be sending the oversized body.
func expectRefused(t *testing.T, url string, body io.Reader) {
	t.Helper()
	req, _ := http.NewRequest("POST", url, body)
	req.Host = testHost
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	readAll(t, resp)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413, got %d", resp.StatusCode)
	}
}

func TestBodySizeLimits(t *testing.T) {
	be := backend(t)
	cfg := server(
		proxyRoute("/echo", be.URL, nil),
	)
	cfg.Spec.MaxBodySize = 8 * common.MiB
	url := startProxy(t, nil, cfg)

	// 5 MB with Content-Length: allowed, fully forwarded.
	if got := readAll(t, do(t, "POST", url+"/echo", bytes.NewReader(make([]byte, 5<<20)), nil)); got != fmt.Sprint(5<<20) {
		t.Fatalf("5MB upload: backend saw %s bytes", got)
	}
	// 9 MB declared: refused up front.
	expectRefused(t, url+"/echo", bytes.NewReader(make([]byte, 9<<20)))

	// 9 MB chunked (no Content-Length): refused while streaming.
	pr, pw := io.Pipe()
	go func() {
		chunk := make([]byte, 64<<10)
		for i := 0; i < 9*16; i++ {
			if _, err := pw.Write(chunk); err != nil {
				return
			}
		}
		pw.Close()
	}()
	expectRefused(t, url+"/echo", pr)
	pr.Close()

	// Default limit (1M) when nothing is configured.
	url2 := startProxy(t, nil, server(proxyRoute("/echo", be.URL, nil)))
	expectRefused(t, url2+"/echo", bytes.NewReader(make([]byte, 2<<20)))

	// Route override beats the global default.
	r := proxyRoute("/echo", be.URL, nil)
	r.MaxBodySize = 3 * common.MiB
	url3 := startProxy(t, &common.ProxyConfig{MaxBodySize: 512 * common.KiB}, server(r))
	if got := readAll(t, do(t, "POST", url3+"/echo", bytes.NewReader(make([]byte, 2<<20)), nil)); got != fmt.Sprint(2<<20) {
		t.Fatalf("route override: backend saw %s", got)
	}
}

func TestLargeDownloadStreams(t *testing.T) {
	be := backend(t)
	url := startProxy(t, nil, server(proxyRoute("/**", be.URL, nil)))
	resp := do(t, "GET", url+"/big", nil, nil)
	body := readAll(t, resp)
	if len(body) != 5<<20 || resp.ContentLength != 5<<20 {
		t.Fatalf("got %d bytes, Content-Length %d", len(body), resp.ContentLength)
	}
}

func TestHeadersHostAndEncodedPath(t *testing.T) {
	be := backend(t)
	r := proxyRoute("/**", be.URL, func(r *common.ReverseProxySpec) { r.PreserveHost = true })
	r.Headers = map[string]string{"X-Test": "yes"}
	url := startProxy(t, nil, server(r))

	resp := do(t, "GET", url+"/info?q=a%20b", nil, nil)
	got := readAll(t, resp)
	if !strings.Contains(got, "host="+testHost) || !strings.Contains(got, "uri=/info?q=a%20b") || !strings.Contains(got, "xrealip=127.0.0.1") {
		t.Fatalf("backend saw %q", got)
	}
	if resp.Header.Get("X-Test") != "yes" {
		t.Fatalf("route header missing")
	}

	url2 := startProxy(t, nil, server(proxyRoute("/**", be.URL, nil)))
	if got := readAll(t, do(t, "GET", url2+"/info", nil, nil)); strings.Contains(got, "host="+testHost) {
		t.Fatalf("host should be backend's without preserveHost: %q", got)
	}
}

func TestGzip(t *testing.T) {
	be := backend(t)
	cfg := server(proxyRoute("/**", be.URL, nil))
	cfg.Spec.Gzip = true
	url := startProxy(t, nil, cfg)

	resp := do(t, "GET", url+"/page", nil, map[string]string{"Accept-Encoding": "gzip"})
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("not gzipped")
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	if !strings.HasPrefix(string(b), "<p>hello</p>") {
		t.Fatalf("bad body")
	}
	// SSE must not be compressed (it would stop being streamed).
	resp = do(t, "GET", url+"/sse", nil, map[string]string{"Accept-Encoding": "gzip"})
	readAll(t, resp)
	if resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("SSE was compressed")
	}
}

func staticTree(t *testing.T) string {
	dir := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "sub"), 0o755))
	must(os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "a.txt"), []byte("A"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "sub", "b.txt"), []byte("B"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "index.html"), []byte("INDEX"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("JS"), 0o644))
	must(os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "공개 파일.txt"), []byte("K"), 0o644))
	return dir
}

func TestStaticAliasListingFallbackHidden(t *testing.T) {
	dir := staticTree(t)
	no := false
	cfg := server(
		common.RouteConfig{Path: "/public/**", Type: common.RouteStatic,
			Static: &common.StaticConfig{Root: dir, StripPrefix: true, Listing: true, SPAFallback: &no}},
		common.RouteConfig{Path: "/assets/**", Type: common.RouteStatic,
			Static:  &common.StaticConfig{Root: dir, SPAFallback: &no},
			Headers: map[string]string{"Cache-Control": "public, immutable"}},
		common.RouteConfig{Path: "/**", Type: common.RouteStatic,
			Static: &common.StaticConfig{Root: dir}},
	)
	cfg.Spec.BlockHiddenFiles = true
	url := startProxy(t, nil, cfg)

	check := func(path string, code int, body string) *http.Response {
		t.Helper()
		resp := do(t, "GET", url+path, nil, nil)
		got := readAll(t, resp)
		if resp.StatusCode != code || (body != "" && !strings.Contains(got, body)) {
			t.Fatalf("%s: got %d %q, want %d %q", path, resp.StatusCode, got, code, body)
		}
		return resp
	}

	check("/public/a.txt", 200, "A")                                       // alias: root/a.txt, not root/public/a.txt
	check("/public/sub/b.txt", 200, "B")                                   // nested
	check("/public/%EA%B3%B5%EA%B0%9C%20%ED%8C%8C%EC%9D%BC.txt", 200, "K") // non-ASCII + space
	resp := check("/public/sub", 301, "")                                  // directory without slash
	if loc := resp.Header.Get("Location"); !strings.HasSuffix(loc, "/public/sub/") {
		t.Fatalf("redirect to %q", loc)
	}
	check("/public/sub/", 200, "b.txt") // listing
	check("/public/missing.txt", 404, "")
	check("/public/../.env", 403, "") // normalized to /.env, blocked
	check("/.env", 403, "")
	check("/public/.env", 403, "")
	check("/.well-known/x", 200, "INDEX") // not blocked; SPA fallback
	resp = check("/assets/app.js", 200, "JS")
	if resp.Header.Get("Cache-Control") != "public, immutable" {
		t.Fatalf("Cache-Control = %q", resp.Header.Get("Cache-Control"))
	}
	check("/assets/nope.js", 404, "")         // no SPA fallback for assets
	check("/some/client/route", 200, "INDEX") // SPA fallback
	check("/", 200, "INDEX")

	// Static files are compressed, with the compressed copy kept out of root.
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), bytes.Repeat([]byte("text "), 2000), 0o644); err != nil {
		t.Fatal(err)
	}
	resp = do(t, "GET", url+"/public/big.txt", nil, map[string]string{"Accept-Encoding": "gzip"})
	readAll(t, resp)
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("static file not compressed")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*.fasthttp.*")); len(m) > 0 {
		t.Fatalf("compressed copies written into root: %v", m)
	}
}

func TestTwoWebsocketRoutesOneDomain(t *testing.T) {
	cfg := server(
		common.RouteConfig{Path: "/mqtt/**", Type: common.RouteWebsocket, Websocket: &common.WebsocketConfig{URL: "ws://127.0.0.1:1/mqtt"}},
		common.RouteConfig{Path: "/ws/**", Type: common.RouteWebsocket, Websocket: &common.WebsocketConfig{URL: "ws://127.0.0.1:2/ws"}},
	)
	p := NewServer([]common.ServerConfig{cfg}, &common.ProxyConfig{})
	h, stop, err := p.buildRouter([]common.ServerConfig{cfg})
	if err != nil || h == nil {
		t.Fatal(err)
	}
	close(stop)
	_ = p
}

func TestByteSizeYAML(t *testing.T) {
	cases := map[string]common.ByteSize{
		"1048576": common.MiB, "512k": 512 * common.KiB, "20M": 20 * common.MiB,
		"2G": 2 * common.GiB, "64mb": 64 * common.MiB,
	}
	for in, want := range cases {
		var v struct {
			S common.ByteSize `yaml:"s"`
		}
		if err := yaml.Unmarshal([]byte("s: "+in), &v); err != nil || v.S != want {
			t.Fatalf("%s: got %d, %v", in, v.S, err)
		}
		out, _ := yaml.Marshal(v)
		var back struct {
			S common.ByteSize `yaml:"s"`
		}
		if err := yaml.Unmarshal(out, &back); err != nil || back.S != want {
			t.Fatalf("round trip %s -> %s", in, out)
		}
	}
	var v struct {
		S common.ByteSize `yaml:"s"`
	}
	if err := yaml.Unmarshal([]byte("s: 20X"), &v); err == nil {
		t.Fatal("20X should fail")
	}
}
