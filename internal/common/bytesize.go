package common

import (
	"fmt"
	"strconv"
	"strings"
)

// ByteSize is a size in bytes that reads from YAML as a plain number (bytes)
// or an nginx-style string with a unit suffix: 512k, 20M, 2G (case-insensitive,
// an optional trailing "B" is accepted: 20MB).
type ByteSize int64

const (
	KiB ByteSize = 1 << 10
	MiB ByteSize = 1 << 20
	GiB ByteSize = 1 << 30
)

// ParseByteSize parses "1048576", "512k", "20M", "2G", "64mb".
func ParseByteSize(s string) (ByteSize, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 0, nil
	}
	s = strings.TrimSuffix(s, "B")
	mult := ByteSize(1)
	switch {
	case strings.HasSuffix(s, "K"):
		mult, s = KiB, strings.TrimSuffix(s, "K")
	case strings.HasSuffix(s, "M"):
		mult, s = MiB, strings.TrimSuffix(s, "M")
	case strings.HasSuffix(s, "G"):
		mult, s = GiB, strings.TrimSuffix(s, "G")
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid size %q (use e.g. 1048576, 512k, 20M, 2G)", s)
	}
	return ByteSize(n) * mult, nil
}

func (b *ByteSize) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var s string
	if err := unmarshal(&s); err != nil {
		return err
	}
	v, err := ParseByteSize(s)
	if err != nil {
		return err
	}
	*b = v
	return nil
}

// MarshalYAML writes the size back in its shortest exact unit form, so configs
// rewritten by the CLI (e.g. after issuing a certificate) stay readable.
func (b ByteSize) MarshalYAML() (interface{}, error) {
	return b.String(), nil
}

func (b ByteSize) String() string {
	switch {
	case b == 0:
		return "0"
	case b%GiB == 0:
		return fmt.Sprintf("%dG", b/GiB)
	case b%MiB == 0:
		return fmt.Sprintf("%dM", b/MiB)
	case b%KiB == 0:
		return fmt.Sprintf("%dk", b/KiB)
	}
	return strconv.FormatInt(int64(b), 10)
}
