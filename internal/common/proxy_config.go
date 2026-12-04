package common

import "time"

type ProxyConfig struct {
	HTTP        HTTPConfig        `yaml:"http"`
	HTTPS       HTTPSConfig       `yaml:"https"`
	HealthCheck HealthCheckConfig `yaml:"healthCheck"`
	Certbot     Certbot           `yaml:"certbot"`

	// RateLimit is the default per-IP rate limit applied to any domain whose
	// own spec does not define one.
	RateLimit *RateLimitConfig `yaml:"rateLimit"`

	// Whitelist controls global IP access: either exempting trusted IPs from
	// rate limiting (mode: bypass) or restricting access to them (mode: allow).
	Whitelist *WhitelistConfig `yaml:"whitelist"`

	// WebPanel is the localhost-only browser config panel that runs alongside
	// the proxy service.
	WebPanel *WebPanelConfig `yaml:"webPanel"`

	// MaxBodySize is the default request body limit for domains and routes
	// that set none (e.g. 10M). Unset means 1M, nginx's default.
	MaxBodySize ByteSize `yaml:"maxBodySize,omitempty"`
}

// WebPanelConfig configures the browser config panel that runs inside the proxy
// service (localhost only).
type WebPanelConfig struct {
	Enabled bool `yaml:"enabled"` // run the panel with the service (default true)
	Port    int  `yaml:"port"`    // localhost port (default 8787)
}

// Whitelist modes.
const (
	WhitelistBypass = "bypass" // listed IPs skip rate limiting; everyone else is served normally
	WhitelistAllow  = "allow"  // only listed IPs may connect; all others get 403
)

type WhitelistConfig struct {
	Mode string   `yaml:"mode"` // "bypass" (default) or "allow"
	IPs  []string `yaml:"ips"`  // individual IPs or CIDR blocks, e.g. 10.0.0.5, 203.0.113.0/24
}

type Certbot struct {
	Email string `yaml:"email"`
}

type HTTPConfig struct {
	ReadTimeout       time.Duration `yaml:"readTimeout"`
	ReadHeaderTimeout time.Duration `yaml:"readHeaderTimeout"`
	WriteTimeout      time.Duration `yaml:"writeTimeout"`
	IdleTimeout       time.Duration `yaml:"idleTimeout"`
	MaxHeaderBytes    int           `yaml:"maxHeaderBytes"`
}

type HTTPSConfig struct {
	ReadTimeout       time.Duration `yaml:"readTimeout"`
	ReadHeaderTimeout time.Duration `yaml:"readHeaderTimeout"`
	WriteTimeout      time.Duration `yaml:"writeTimeout"`
	IdleTimeout       time.Duration `yaml:"idleTimeout"`
	MaxHeaderBytes    int           `yaml:"maxHeaderBytes"`
}

type HealthCheckConfig struct {
	Enabled  bool          `yaml:"enabled"`
	Path     string        `yaml:"path"`
	Interval time.Duration `yaml:"interval"`
}
