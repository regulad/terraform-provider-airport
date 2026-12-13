// SPDX-License-Identifier: MPL-2.0

package acp

// ACP's framing and transports, ported from jackhumphries/airport-utility's
// backend/acp.py (make_header, parse_header, ACPPlainTransport,
// ACPEncryptedTransport, ACPStreamCipher, connect_acp) at 79fa9d9a.

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/adler32"
	"io"
	"net"
	"strconv"
	"syscall"
	"time"
)

// Port is ACP's TCP port.
const Port = 5009

const (
	headerLen   = 128
	streamSize  = 0xFFFFFFFF // a body size announcing a streamed response
	maxBodySize = 0x180000   // AirPort Utility's own guard
	recordLen   = 12         // a property record: name, flags, size

	commandAuth        = 0x1A
	commandGetProperty = 0x14
	commandRPC         = 0x19
)

var magic = []byte("acpp")

// defaultClientToken is the 32-byte token AirPort Utility sends in its
// headers, which the base station accepts for sign-in and property reads
// (acp.py's DEFAULT_CLIENT_TOKEN).
var defaultClientToken = mustHex("0e39f805c401554f0cac857d868ab5173e09c835f431657f3c9cb56d969aa507")

type header struct {
	bodySize uint32
	flags    uint32
	command  uint32
	status   int32
}

// makeHeader builds the 128-byte header for body. ACP's checksum is
// Adler-32: acp.py's acp_adler32 reduces in AirPort Utility's chunks, which
// gives the same sums.
func makeHeader(body []byte, flags, command uint32, token []byte, bodySize uint32) []byte {
	h := make([]byte, headerLen)
	copy(h[0:4], magic)
	copy(h[4:8], []byte{0x00, 0x03, 0x00, 0x01})
	binary.BigEndian.PutUint32(h[16:20], bodySize)
	binary.BigEndian.PutUint32(h[20:24], flags)
	binary.BigEndian.PutUint32(h[28:32], command)
	copy(h[48:80], token)
	// The body's checksum is part of the header's, so it is written first.
	binary.BigEndian.PutUint32(h[12:16], adler32.Checksum(body))
	binary.BigEndian.PutUint32(h[8:12], adler32.Checksum(h))
	return h
}

func parseHeader(h []byte) (header, error) {
	if len(h) != headerLen || string(h[0:4]) != string(magic) {
		return header{}, errors.New("acp: bad header magic")
	}
	return header{
		bodySize: binary.BigEndian.Uint32(h[16:20]),
		flags:    binary.BigEndian.Uint32(h[20:24]),
		command:  binary.BigEndian.Uint32(h[28:32]),
		status:   int32(binary.BigEndian.Uint32(h[32:36])), //nolint:gosec // the field is a signed status
	}, nil
}

// conn is one ACP connection. It starts in cleartext for SRP sign-in and is
// switched to AES-128-CTR, one stream each way, once sign-in succeeds.
type conn struct {
	c        net.Conn
	token    []byte
	request  cipher.Stream
	response cipher.Stream
}

// dial connects to ACP on host, with a TTL and hop limit of 255, as
// connect_acp sets them.
func dial(ctx context.Context, host string, timeout time.Duration) (*conn, error) {
	d := net.Dialer{
		Timeout: timeout,
		Control: func(network, _ string, rc syscall.RawConn) error {
			var setErr error
			err := rc.Control(func(fd uintptr) {
				if network == "tcp6" {
					setErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_UNICAST_HOPS, 255) //nolint:gosec // a socket descriptor
				} else {
					setErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TTL, 255) //nolint:gosec // a socket descriptor
				}
			})
			if err != nil {
				return err
			}
			return setErr
		},
	}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(Port)))
	if err != nil {
		return nil, fmt.Errorf("acp: connecting to %s: %w", host, err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(deadline)
	}
	return &conn{c: c, token: defaultClientToken}, nil
}

func (c *conn) Close() error { return c.c.Close() }

// encrypt switches the connection to encryption with the keys and IVs
// sign-in produced.
func (c *conn) encrypt(requestKey, responseKey, requestIV, responseIV []byte) error {
	for _, k := range [][]byte{requestKey, responseKey, requestIV, responseIV} {
		if len(k) != 16 {
			return errors.New("acp: keys and IVs must be 16 bytes")
		}
	}
	req, err := aes.NewCipher(requestKey)
	if err != nil {
		return err
	}
	resp, err := aes.NewCipher(responseKey)
	if err != nil {
		return err
	}
	// ACPStreamCipher is AES-CTR with a 16-byte big-endian counter, which
	// is crypto/cipher's CTR.
	c.request = cipher.NewCTR(req, requestIV)
	c.response = cipher.NewCTR(resp, responseIV)
	return nil
}

func (c *conn) write(p []byte) error {
	if c.request != nil {
		out := make([]byte, len(p))
		c.request.XORKeyStream(out, p)
		p = out
	}
	_, err := c.c.Write(p)
	return err
}

func (c *conn) readFull(n int) ([]byte, error) {
	p := make([]byte, n)
	if _, err := io.ReadFull(c.c, p); err != nil {
		return nil, fmt.Errorf("acp: reading: %w", err)
	}
	if c.response != nil {
		c.response.XORKeyStream(p, p)
	}
	return p, nil
}

func (c *conn) send(body []byte, flags, command uint32) error {
	return c.write(append(makeHeader(body, flags, command, c.token, uint32(len(body))), body...)) //nolint:gosec // bodies are far below 4 GiB
}

func (c *conn) recv() (header, []byte, error) {
	raw, err := c.readFull(headerLen)
	if err != nil {
		return header{}, nil, err
	}
	h, err := parseHeader(raw)
	if err != nil {
		return header{}, nil, err
	}
	if h.bodySize == streamSize {
		return h, nil, nil
	}
	if h.bodySize > maxBodySize {
		return header{}, nil, fmt.Errorf("acp: implausible body size %d", h.bodySize)
	}
	body, err := c.readFull(int(h.bodySize))
	return h, body, err
}
