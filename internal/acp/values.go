// SPDX-License-Identifier: MPL-2.0

package acp

import (
	"context"
	"encoding/binary"
	"fmt"
	"net/netip"
	"strings"
)

// Properties are the raw values of one read, keyed by property name.
type Properties map[string][]byte

// Has reports whether name was read.
func (p Properties) Has(name string) bool {
	_, ok := p[name]
	return ok
}

// String reads a text property, without its trailing NUL bytes.
func (p Properties) String(name string) (string, error) {
	v, ok := p[name]
	if !ok {
		return "", fmt.Errorf("acp: %s wasn't read", name)
	}
	return strings.TrimRight(string(v), "\x00"), nil
}

// Uint32 reads a 32-bit big-endian integer property.
func (p Properties) Uint32(name string) (uint32, error) {
	v, ok := p[name]
	if !ok || len(v) != 4 {
		return 0, fmt.Errorf("acp: %s isn't a 4-byte integer", name)
	}
	return binary.BigEndian.Uint32(v), nil
}

// Bool reads a one-byte boolean property.
func (p Properties) Bool(name string) (bool, error) {
	v, ok := p[name]
	if !ok || len(v) != 1 {
		return false, fmt.Errorf("acp: %s isn't a 1-byte boolean", name)
	}
	return v[0] != 0, nil
}

// Addr reads a 4-byte IPv4 or 16-byte IPv6 address property.
func (p Properties) Addr(name string) (netip.Addr, error) {
	v, ok := p[name]
	if !ok {
		return netip.Addr{}, fmt.Errorf("acp: %s wasn't read", name)
	}
	a, ok := netip.AddrFromSlice(v)
	if !ok {
		return netip.Addr{}, fmt.Errorf("acp: %s isn't an address", name)
	}
	return a, nil
}

// Dict reads a CFB0 dictionary property.
func (p Properties) Dict(name string) (*Dict, error) {
	v, ok := p[name]
	if !ok {
		return nil, fmt.Errorf("acp: %s wasn't read", name)
	}
	d, err := Unmarshal(v)
	if err != nil {
		return nil, fmt.Errorf("acp: %s: %w", name, err)
	}
	dict, ok := d.(*Dict)
	if !ok {
		return nil, fmt.Errorf("acp: %s isn't a dictionary", name)
	}
	return dict, nil
}

// Read opens a session, reads names, and closes it. A property the base
// station doesn't have fails the read.
func (cl *Client) Read(ctx context.Context, names ...string) (Properties, error) {
	s, err := cl.Open(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	values, failures, err := s.ReadProperties(ctx, names...)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if err := failures[n]; err != nil {
			return nil, err
		}
	}
	return values, nil
}
