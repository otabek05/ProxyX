package configmgr

import (
	"ProxyX/internal/common"
	"testing"

	"gopkg.in/yaml.v2"
)

// The printed examples must stay valid as the schema evolves.
func TestExamplesParse(t *testing.T) {
	var srv common.ServerConfig
	if err := yaml.UnmarshalStrict([]byte(ServerExample), &srv); err != nil {
		t.Fatalf("server example: %v", err)
	}
	if err := Validate(&srv); err != nil {
		t.Fatalf("server example: %v", err)
	}
	if srv.Spec.MaxBodySize != 20*common.MiB || srv.Spec.Routes[0].ReverseProxy.Timeout.Seconds() != 60 {
		t.Fatalf("server example fields not parsed: %+v", srv.Spec)
	}
	if err := ValidateGlobal([]byte(GlobalExample)); err != nil {
		t.Fatalf("global example: %v", err)
	}
}
