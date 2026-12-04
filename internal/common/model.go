package common

import "time"

type ServerConfig struct {
	ApiVersion string    `yaml:"apiVersion"`
	Kind       string    `yaml:"kind"`
	Metadata   Metadata  `yaml:"metadata"`
	Spec       ProxySpec `yaml:"spec"`
}

type Metadata struct {
	Name      string `yaml:"name"`
	Namespace string `yaml:"namespace"`
}

type ProxySpec struct {
	Domain    string           `yaml:"domain"`
	TLS       *TLSConfig       `yaml:"tls"`
	RateLimit *RateLimitConfig `yaml:"rateLimit"`

	// MaxBodySize caps request bodies for every route of this domain (nginx
	// client_max_body_size), e.g. 20M or 2G. A route can override it. Unset
	// falls back to the global maxBodySize, then 1M.
	MaxBodySize ByteSize `yaml:"maxBodySize,omitempty"`

	// BlockHiddenFiles answers 403 for any path with a segment starting with
	// "." (/.env, /.git/config, /a/.htpasswd), except /.well-known/.
	BlockHiddenFiles bool `yaml:"blockHiddenFiles,omitempty"`

	// Gzip compresses buffered reverse-proxy responses with a text-like
	// content type when the client accepts gzip. Static files are always
	// served compressed when the client accepts it; streamed responses
	// (SSE, large downloads) are never compressed.
	Gzip bool `yaml:"gzip,omitempty"`

	Routes []RouteConfig `yaml:"routes"`
}

type TLSConfig struct {
	CertFile string `yaml:"certFile"`
	KeyFile  string `yaml:"keyFile"`
}

type RateLimitConfig struct {
	Requests      int `yaml:"requests"`
	WindowSeconds int `yaml:"windowSeconds"`
}

type RouteConfig struct {
	Name         string            `yaml:"name"`
	Path         string            `yaml:"path"`
	Type         RouteType         `yaml:"type,omitempty"`
	Static       *StaticConfig     `yaml:"static,omitempty"`
	ReverseProxy *ReverseProxySpec `yaml:"reverseProxy"`
	Websocket    *WebsocketConfig  `yaml:"websocket"`

	// MaxBodySize overrides the domain's maxBodySize for this route.
	MaxBodySize ByteSize `yaml:"maxBodySize,omitempty"`

	// Headers are set on every response of this route (nginx add_header),
	// e.g. Cache-Control: "public, max-age=31536000, immutable".
	Headers map[string]string `yaml:"headers,omitempty"`
}

type StaticConfig struct {
	Root string `yaml:"root"`

	// StripPrefix removes the route's path prefix before looking up the file,
	// like nginx alias: path /public/** with root /srv/pub serves
	// /public/a.txt from /srv/pub/a.txt instead of /srv/pub/public/a.txt.
	StripPrefix bool `yaml:"stripPrefix,omitempty"`

	// Listing shows an HTML index of directories that have no index.html
	// (nginx autoindex).
	Listing bool `yaml:"listing,omitempty"`

	// SPAFallback serves <root>/index.html for paths with no matching file,
	// for single-page apps. Defaults to true; set false to answer 404.
	SPAFallback *bool `yaml:"spaFallback,omitempty"`
}

// FallbackEnabled reports whether missing files fall back to index.html.
func (s *StaticConfig) FallbackEnabled() bool {
	return s.SPAFallback == nil || *s.SPAFallback
}

type ReverseProxySpec struct {
	Servers []ProxyServer `yaml:"servers"`

	// Timeout is how long the backend may stay silent while ProxyX sends the
	// request or waits for / reads the response (nginx proxy_read_timeout and
	// proxy_send_timeout). It is an idle timeout, so a stream (SSE, a large
	// download) can run longer as long as data keeps flowing. Default 60s.
	Timeout time.Duration `yaml:"timeout,omitempty"`

	// ConnectTimeout bounds connecting to a backend. Default 10s.
	ConnectTimeout time.Duration `yaml:"connectTimeout,omitempty"`

	// PreserveHost forwards the client's Host header (nginx
	// proxy_set_header Host $host) instead of the backend's host:port.
	PreserveHost bool `yaml:"preserveHost,omitempty"`
}

type ProxyServer struct {
	URL string `yaml:"url"`
}

type WebsocketConfig struct {
	URL string `yaml:"url"`
}

func ToDomainList(p []ServerConfig) []string {
	var domains []string
	for _, server := range p {
		domains = append(domains, server.Spec.Domain)
	}

	return domains
}
