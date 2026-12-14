// SPDX-License-Identifier: MPL-2.0

package acp

// The CFB0 codec of ACP's dictionaries, ported from
// jackhumphries/airport-utility's backend/cfb0.py (CFB0Reader, cfb0_value,
// cfb0_dumps, cfb0_loads) at 79fa9d9a.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

var (
	cfb0Magic   = []byte("CFB0")
	cfb0Trailer = []byte("END!")
)

// Int is a CFB0 integer, which keeps the byte width it was encoded with so
// that a value read and written back encodes the same.
type Int struct {
	Value uint64
	Width int // 1, 2, 4 or 8
}

// NewInt returns the narrowest Int that holds v, as cfb0_int chooses.
func NewInt(v uint64) Int {
	switch {
	case v <= 0xFF:
		return Int{v, 1}
	case v <= 0xFFFF:
		return Int{v, 2}
	case v <= 0xFFFFFFFF:
		return Int{v, 4}
	}
	return Int{v, 8}
}

// Dict is a CFB0 dictionary. Its keys keep their order, which the base
// station's own encoding has and a write should keep.
type Dict struct {
	keys   []string
	values map[string]any
}

// NewDict returns an empty Dict.
func NewDict() *Dict {
	return &Dict{values: map[string]any{}}
}

// Set sets key to v, appending key if it is new.
func (d *Dict) Set(key string, v any) *Dict {
	if _, ok := d.values[key]; !ok {
		d.keys = append(d.keys, key)
	}
	d.values[key] = v
	return d
}

// Get returns key's value.
func (d *Dict) Get(key string) (any, bool) {
	v, ok := d.values[key]
	return v, ok
}

// Keys returns the keys in order.
func (d *Dict) Keys() []string {
	return append([]string(nil), d.keys...)
}

// Len returns the number of keys.
func (d *Dict) Len() int { return len(d.keys) }

// Clone returns a copy of d whose keys can be set without changing d. The
// values themselves are shared.
func (d *Dict) Clone() *Dict {
	c := &Dict{keys: d.Keys(), values: make(map[string]any, len(d.values))}
	for k, v := range d.values {
		c.values[k] = v
	}
	return c
}

// Marshal encodes v as one complete CFB0 object. v is a bool, Int, an
// unsigned or non-negative integer, string, []byte, []any or *Dict.
func Marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	b.Write(cfb0Magic)
	if err := encodeValue(&b, v); err != nil {
		return nil, err
	}
	b.Write(cfb0Trailer)
	return b.Bytes(), nil
}

func encodeInt(b *bytes.Buffer, n Int) error {
	marker := map[int]byte{1: 0x10, 2: 0x11, 4: 0x12, 8: 0x13}[n.Width]
	if marker == 0 || (n.Width < 8 && n.Value >= 1<<(8*n.Width)) {
		return fmt.Errorf("cfb0: integer %d doesn't fit width %d", n.Value, n.Width)
	}
	b.WriteByte(marker)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], n.Value)
	b.Write(buf[8-n.Width:])
	return nil
}

func encodeValue(b *bytes.Buffer, v any) error {
	switch v := v.(type) {
	case bool:
		if v {
			b.WriteByte(0x09)
		} else {
			b.WriteByte(0x08)
		}
	case Int:
		return encodeInt(b, v)
	case int:
		if v < 0 {
			return errors.New("cfb0: negative integer")
		}
		return encodeInt(b, NewInt(uint64(v)))
	case uint32:
		return encodeInt(b, NewInt(uint64(v)))
	case uint64:
		return encodeInt(b, NewInt(v))
	case string:
		b.WriteByte('p')
		b.WriteString(v)
		b.WriteByte(0)
	case []byte:
		n := len(v)
		switch {
		case n < 0x0F:
			b.WriteByte(0x40 | byte(n))
		default:
			b.WriteByte('O')
			if err := encodeInt(b, NewInt(uint64(n))); err != nil {
				return err
			}
		}
		b.Write(v)
	case []any:
		b.WriteByte(0xA0)
		for _, item := range v {
			if err := encodeValue(b, item); err != nil {
				return err
			}
		}
		b.WriteByte(0)
	case *Dict:
		b.WriteByte(0xD0)
		for _, k := range v.keys {
			b.WriteByte('p')
			b.WriteString(k)
			b.WriteByte(0)
			if err := encodeValue(b, v.values[k]); err != nil {
				return err
			}
		}
		b.WriteByte(0)
	default:
		return fmt.Errorf("cfb0: unsupported type %T", v)
	}
	return nil
}

// Unmarshal decodes one complete CFB0 object. Integers decode as Int,
// dictionaries as *Dict, arrays as []any, blobs as []byte.
func Unmarshal(data []byte) (any, error) {
	if !bytes.HasPrefix(data, cfb0Magic) {
		return nil, errors.New("cfb0: missing magic")
	}
	r := &reader{data: data[len(cfb0Magic):]}
	v, err := r.value()
	if err != nil {
		return nil, err
	}
	trailer, err := r.read(len(cfb0Trailer))
	if err != nil || !bytes.Equal(trailer, cfb0Trailer) {
		return nil, errors.New("cfb0: missing END! trailer")
	}
	if r.pos != len(r.data) {
		return nil, errors.New("cfb0: trailing data")
	}
	return v, nil
}

// IsCFB0 reports whether data is a CFB0 object.
func IsCFB0(data []byte) bool { return bytes.HasPrefix(data, cfb0Magic) }

type reader struct {
	data []byte
	pos  int
}

func (r *reader) read(n int) ([]byte, error) {
	if n < 0 || r.pos+n > len(r.data) {
		return nil, errors.New("cfb0: truncated")
	}
	out := r.data[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *reader) cString() (string, error) {
	end := bytes.IndexByte(r.data[r.pos:], 0)
	if end < 0 {
		return "", errors.New("cfb0: unterminated string")
	}
	s := string(r.data[r.pos : r.pos+end])
	r.pos += end + 1
	return s, nil
}

func (r *reader) intPayload(width int) (Int, error) {
	raw, err := r.read(width)
	if err != nil {
		return Int{}, err
	}
	var buf [8]byte
	copy(buf[8-width:], raw)
	return Int{binary.BigEndian.Uint64(buf[:]), width}, nil
}

func (r *reader) peekEnd() (bool, error) {
	if r.pos >= len(r.data) {
		return false, errors.New("cfb0: unterminated container")
	}
	if r.data[r.pos] == 0 {
		r.pos++
		return true, nil
	}
	return false, nil
}

func (r *reader) value() (any, error) {
	m, err := r.read(1)
	if err != nil {
		return nil, err
	}
	marker := m[0]
	switch {
	case marker == 0x08:
		return false, nil
	case marker == 0x09:
		return true, nil
	case marker >= 0x10 && marker <= 0x13:
		return r.intPayload(1 << (marker - 0x10))
	case marker >= 0x40 && marker <= 0x4E:
		b, err := r.read(int(marker & 0x0F))
		return append([]byte(nil), b...), err
	case marker == 0x4F:
		lm, err := r.read(1)
		if err != nil {
			return nil, err
		}
		if lm[0] < 0x10 || lm[0] > 0x13 {
			return nil, fmt.Errorf("cfb0: unsupported blob length marker %#x", lm[0])
		}
		size, err := r.intPayload(1 << (lm[0] - 0x10))
		if err != nil {
			return nil, err
		}
		if size.Value > uint64(len(r.data)) {
			return nil, errors.New("cfb0: truncated blob")
		}
		b, err := r.read(int(size.Value))
		return append([]byte(nil), b...), err
	case marker == 0x70:
		return r.cString()
	case marker == 0xA0:
		values := []any{}
		for {
			end, err := r.peekEnd()
			if err != nil {
				return nil, err
			}
			if end {
				return values, nil
			}
			v, err := r.value()
			if err != nil {
				return nil, err
			}
			values = append(values, v)
		}
	case marker == 0xD0:
		d := NewDict()
		for {
			end, err := r.peekEnd()
			if err != nil {
				return nil, err
			}
			if end {
				return d, nil
			}
			km, err := r.read(1)
			if err != nil {
				return nil, err
			}
			if km[0] != 'p' {
				return nil, errors.New("cfb0: expected a string key")
			}
			k, err := r.cString()
			if err != nil {
				return nil, err
			}
			v, err := r.value()
			if err != nil {
				return nil, err
			}
			d.Set(k, v)
		}
	}
	return nil, fmt.Errorf("cfb0: unsupported value marker %#x", marker)
}
