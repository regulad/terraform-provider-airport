// SPDX-License-Identifier: MPL-2.0

// Package acp is a client of the AirPort Configuration Protocol (ACP), which
// AirPort Utility speaks to AirPort base stations on TCP port 5009. It is a Go
// port of the protocol code in jackhumphries/airport-utility's backend/ at
// 79fa9d9a (MIT; licenses/airport-utility-LICENSE.txt): sign-in with SRP,
// AES-CTR session encryption, property reads, and writes through acpd's
// dirty-plist RPC. It speaks ACP version 2, which base stations from the
// 802.11n AirPort Extreme (A1354) on speak.
package acp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// Client reaches one base station.
type Client struct {
	Host     string
	Password string
	// Timeout bounds each connection; 0 means 20 seconds.
	Timeout time.Duration
	// Random supplies sign-in's randomness; nil means crypto/rand.
	Random io.Reader
}

// PropertyError is a property the base station answered with an error.
type PropertyError struct {
	Name   string
	Status int32
}

func (e *PropertyError) Error() string {
	return fmt.Sprintf("acp: property %s failed with status %d", e.Name, e.Status)
}

// Session is one signed-in connection.
type Session struct {
	c       *conn
	release func()
}

// hostLocks hold one session at a time per base station: a burst of sign-ins
// gets the same refusal as a wrong password (status -6754).
var hostLocks sync.Map

func lockHost(host string) func() {
	m, _ := hostLocks.LoadOrStore(host, &sync.Mutex{})
	mu := m.(*sync.Mutex) //nolint:forcetypeassert // only *sync.Mutex is stored
	mu.Lock()
	return mu.Unlock
}

// configLocks hold one change at a time per base station. A change reads the
// whole profile and writes it back with its own settings changed, so two at
// once would leave only the later one's in the profile.
var configLocks sync.Map

// LockConfig holds the base station's configuration for one change, from
// reading it to reading it back, and returns the function that releases it.
// It is separate from the session lock, which each read and write in between
// takes in turn.
func (cl *Client) LockConfig() func() {
	m, _ := configLocks.LoadOrStore(cl.Host, &sync.Mutex{})
	mu := m.(*sync.Mutex) //nolint:forcetypeassert // only *sync.Mutex is stored
	mu.Lock()
	return mu.Unlock
}

// signInRetries are the waits before trying a refused sign-in again: the
// base station refuses one for a moment after a burst of them, with the
// status a wrong password gets.
var signInRetries = []time.Duration{3 * time.Second, 6 * time.Second}

// Open connects and signs in, one session at a time per base station.
func (cl *Client) Open(ctx context.Context) (*Session, error) {
	release := lockHost(cl.Host)
	for attempt := 0; ; attempt++ {
		s, err := cl.open(ctx)
		if err == nil {
			s.release = release
			return s, nil
		}
		if !errors.Is(err, ErrAuthentication) || attempt >= len(signInRetries) {
			release()
			return nil, err
		}
		select {
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		case <-time.After(signInRetries[attempt]):
		}
	}
}

func (cl *Client) open(ctx context.Context) (*Session, error) {
	timeout := cl.Timeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, err := dial(ctx, cl.Host, timeout)
	if err != nil {
		return nil, err
	}
	if err := authenticate(c, cl.Password, cl.Random); err != nil {
		_ = c.Close()
		return nil, err
	}
	// A session outlives the dial's deadline; each call sets its own.
	_ = c.c.SetDeadline(time.Time{})
	return &Session{c: c}, nil
}

// Close ends the session.
func (s *Session) Close() error {
	err := s.c.Close()
	if s.release != nil {
		s.release()
		s.release = nil
	}
	return err
}

func (s *Session) deadline(ctx context.Context) {
	if d, ok := ctx.Deadline(); ok {
		_ = s.c.c.SetDeadline(d)
	} else {
		_ = s.c.c.SetDeadline(time.Now().Add(60 * time.Second))
	}
}

func record(name string, flags, size uint32) []byte {
	r := make([]byte, recordLen)
	copy(r[0:4], name)
	binary.BigEndian.PutUint32(r[4:8], flags)
	binary.BigEndian.PutUint32(r[8:12], size)
	return r
}

func parseRecord(r []byte) (name string, flags, size uint32) {
	if string(r[0:4]) != "\x00\x00\x00\x00" {
		name = string(r[0:4])
	}
	return name, binary.BigEndian.Uint32(r[4:8]), binary.BigEndian.Uint32(r[8:12])
}

// ReadProperties reads properties by their four-character names in one
// request (modern.py's read_properties). A property the base station
// doesn't have is in the second map, as a *PropertyError.
func (s *Session) ReadProperties(ctx context.Context, names ...string) (map[string][]byte, map[string]error, error) {
	if len(names) == 0 {
		return map[string][]byte{}, map[string]error{}, nil
	}
	s.deadline(ctx)
	var body []byte
	for _, n := range names {
		if len(n) != 4 {
			return nil, nil, fmt.Errorf("acp: property name %q isn't four characters", n)
		}
		body = append(body, record(n, 0, 0)...)
	}
	if err := s.c.send(body, 0, commandGetProperty); err != nil {
		return nil, nil, err
	}
	h, resp, err := s.c.recv()
	if err != nil {
		return nil, nil, err
	}
	if h.command != commandGetProperty {
		return nil, nil, fmt.Errorf("acp: property response has command %#x", h.command)
	}
	if h.status != 0 {
		return nil, nil, fmt.Errorf("acp: property request failed with status %d", h.status)
	}
	values, failures := map[string][]byte{}, map[string]error{}
	// An anonymous record answers the next property not yet answered.
	nextUnanswered := func() string {
		for _, n := range names {
			_, ok1 := values[n]
			_, ok2 := failures[n]
			if !ok1 && !ok2 {
				return n
			}
		}
		return ""
	}
	// handle records one result, and reports the stream's end: an anonymous
	// record whose value is four zero bytes.
	handle := func(name string, flags uint32, value []byte) bool {
		if name == "" && string(value) == "\x00\x00\x00\x00" {
			return true
		}
		if name == "" {
			name = nextUnanswered()
			if name == "" {
				return false
			}
		}
		if flags&1 != 0 {
			var status int32
			if len(value) == 4 {
				status = int32(binary.BigEndian.Uint32(value)) //nolint:gosec // a signed status
			}
			failures[name] = &PropertyError{Name: name, Status: status}
		} else {
			values[name] = value
		}
		return false
	}
	if h.bodySize == streamSize {
		for {
			r, err := s.c.readFull(recordLen)
			if err != nil {
				return nil, nil, err
			}
			name, flags, size := parseRecord(r)
			if size > maxBodySize {
				return nil, nil, fmt.Errorf("acp: implausible property size %d", size)
			}
			value, err := s.c.readFull(int(size))
			if err != nil {
				return nil, nil, err
			}
			if handle(name, flags, value) {
				return values, failures, nil
			}
		}
	}
	for off := 0; off < len(resp); {
		if len(resp)-off < recordLen {
			return nil, nil, errors.New("acp: truncated property record")
		}
		name, flags, size := parseRecord(resp[off : off+recordLen])
		off += recordLen
		if int(size) > len(resp)-off {
			return nil, nil, errors.New("acp: truncated property value")
		}
		if handle(name, flags, resp[off:off+int(size)]) {
			break
		}
		off += int(size)
	}
	return values, failures, nil
}

// RPC calls one of acpd's functions (session.py's rpc_call) and returns its
// decoded answer.
func (s *Session) RPC(ctx context.Context, function string, inputs *Dict, flags uint32) (*Dict, error) {
	s.deadline(ctx)
	req, err := Marshal(NewDict().Set("function", function).Set("inputs", inputs))
	if err != nil {
		return nil, err
	}
	if err := s.c.send(req, flags, commandRPC); err != nil {
		return nil, err
	}
	h, body, err := s.c.recv()
	if err != nil {
		return nil, err
	}
	if h.command != commandRPC {
		return nil, fmt.Errorf("acp: %s answered with command %#x", function, h.command)
	}
	if h.status != 0 {
		return nil, fmt.Errorf("acp: %s failed with status %d", function, h.status)
	}
	if len(body) == 0 {
		return NewDict(), nil
	}
	v, err := Unmarshal(body)
	if err != nil {
		return nil, err
	}
	d, ok := v.(*Dict)
	if !ok {
		return nil, fmt.Errorf("acp: %s answered with %T", function, v)
	}
	if st, ok := d.Get("status"); ok {
		if n, ok := st.(Int); ok && n.Value != 0 {
			return nil, fmt.Errorf("acp: %s returned status %d", function, n.Value)
		}
	}
	return d, nil
}

// headerToken is AirPort Utility's obfuscation of the password into the
// 32-byte header token that writes send (session.py's acp_header_token).
func headerToken(password string) []byte {
	key := mustHex("5b6faf5d9d5b0e1351f2da1de7e8d673")
	plain := make([]byte, 32)
	copy(plain, password)
	out := make([]byte, 32)
	for i := range out {
		out[i] = plain[i] ^ key[i&0x0F] ^ byte(0x55+i)
	}
	return out
}

// SetDirty writes settings through acpd's dirty-plist RPCs, as
// airport_backend.py's write_dirty_settings does: acpd.parseDirtyPlist
// validates them, then acpd.setDirtyPlist applies them, unless dryRun. The
// base station may restart to apply them, which ends the session.
func (cl *Client) SetDirty(ctx context.Context, dirty *Dict, dryRun bool) error {
	if dirty.Len() == 0 {
		return errors.New("acp: no settings to write")
	}
	s, err := cl.Open(ctx)
	if err != nil {
		return err
	}
	defer s.Close()
	// Writes send the password's token, as open_encrypted_transport does.
	s.c.token = headerToken(cl.Password)
	inputs := NewDict().Set("drTY", dirty).Set("allowMinimal", true)
	if _, err := s.RPC(ctx, "acpd.parseDirtyPlist", inputs, 4); err != nil {
		return err
	}
	if dryRun {
		return nil
	}
	_, err = s.RPC(ctx, "acpd.setDirtyPlist", inputs, 0)
	return err
}
