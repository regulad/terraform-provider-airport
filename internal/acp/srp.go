// SPDX-License-Identifier: MPL-2.0

package acp

// ACP's SRP sign-in, ported from jackhumphries/airport-utility's
// backend/srp.py (applesrp_client_proof, authenticate, derive_keys) at
// 79fa9d9a: SRP-6a over SHA-1 as Apple's AppleSRP computes it, with the
// session key expanded by MGF1-SHA1. The password never crosses the network.

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // AppleSRP's SRP-6a is defined over SHA-1
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
)

// srpUsername is the one account a base station has.
const srpUsername = "admin"

// The salts and rounds of the PBKDF2-HMAC-SHA1 keys derived from the SRP
// session key (acp.py's ACP_REQUEST_SALT and ACP_RESPONSE_SALT).
var (
	requestSalt  = mustHex("f072fa3f66b410a135fae8e6d1d43d5f")
	responseSalt = mustHex("bd0682c9fe79325bc73655f4174b996c")
)

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func sum(parts ...[]byte) []byte {
	h := sha1.New() //nolint:gosec // see the import
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// minBytes is AppleSRP's BigIntegerToCstr: big-endian, no leading zeros,
// and one zero byte for zero.
func minBytes(v *big.Int) []byte {
	if v.Sign() == 0 {
		return []byte{0}
	}
	return v.Bytes()
}

func padded(v *big.Int, n int) []byte {
	b := minBytes(v)
	out := make([]byte, n)
	copy(out[n-len(b):], b)
	return out
}

func expandKey(seed []byte, n int) []byte {
	var out []byte
	for counter := uint32(0); len(out) < n; counter++ {
		var c [4]byte
		binary.BigEndian.PutUint32(c[:], counter)
		out = append(out, sum(seed, c[:])...)
	}
	return out[:n]
}

type srpChallenge struct {
	modulus, generator, salt, serverPublic []byte
}

type srpResult struct {
	publicKey, proof, sessionKey []byte
}

// clientProof computes the client's public key, proof and session key for a
// challenge; random supplies the private exponent's bytes.
func clientProof(username, password string, ch srpChallenge, random io.Reader) (srpResult, error) {
	n := new(big.Int).SetBytes(ch.modulus)
	g := new(big.Int).SetBytes(ch.generator)
	b := new(big.Int).SetBytes(ch.serverPublic)
	if n.Sign() <= 0 || g.Sign() <= 0 {
		return srpResult{}, errors.New("acp: SRP challenge has an invalid modulus or generator")
	}
	if b.Sign() <= 0 || b.Cmp(n) >= 0 {
		return srpResult{}, errors.New("acp: SRP server public key is out of range")
	}
	nLen := (n.BitLen() + 7) / 8
	bBytes := padded(b, nLen)

	x := new(big.Int).SetBytes(sum(ch.salt, sum([]byte(username+":"+password))))
	v := new(big.Int).Exp(g, x, n)

	aRaw := make([]byte, nLen)
	if _, err := io.ReadFull(random, aRaw); err != nil {
		return srpResult{}, err
	}
	// srp.py adds the modulus's bit length to the random bytes; kept so the
	// port computes the same values from the same bytes.
	a := new(big.Int).SetBytes(aRaw)
	a.Add(a, big.NewInt(int64(n.BitLen())))
	aPub := new(big.Int).Exp(g, a, n)
	if aPub.Sign() <= 0 {
		return srpResult{}, errors.New("acp: SRP client public key is invalid")
	}
	aBytes := minBytes(aPub)

	k := new(big.Int).SetBytes(sum(minBytes(n), padded(g, nLen)))
	u := new(big.Int).SetBytes(sum(padded(aPub, nLen), bBytes))
	if k.Sign() == 0 || u.Sign() == 0 {
		return srpResult{}, errors.New("acp: SRP parameter is zero")
	}
	// S = (B - k*v) ^ (a + u*x) mod N
	base := new(big.Int).Sub(b, new(big.Int).Mul(k, v))
	base.Mod(base, n)
	exp := new(big.Int).Add(a, new(big.Int).Mul(u, x))
	secret := new(big.Int).Exp(base, exp, n)
	key := expandKey(minBytes(secret), 40)

	hn, hg := sum(ch.modulus), sum(ch.generator)
	mixed := make([]byte, len(hn))
	for i := range hn {
		mixed[i] = hn[i] ^ hg[i]
	}
	proof := sum(mixed, sum([]byte(username)), ch.salt, aBytes, bBytes, key)
	return srpResult{
		publicKey:  padded(aPub, len(ch.modulus)),
		proof:      proof,
		sessionKey: key,
	}, nil
}

func bytesField(d *Dict, key string) ([]byte, error) {
	v, ok := d.Get(key)
	if !ok {
		return nil, fmt.Errorf("acp: SRP message lacks %s", key)
	}
	switch v := v.(type) {
	case []byte:
		return v, nil
	case Int:
		// A one-byte generator may arrive as an integer.
		return minBytes(new(big.Int).SetUint64(v.Value)), nil
	}
	return nil, fmt.Errorf("acp: SRP field %s has type %T", key, v)
}

// authenticate signs in on c and switches it to encryption.
func authenticate(c *conn, password string, random io.Reader) error {
	if random == nil {
		random = rand.Reader
	}
	start, err := Marshal(NewDict().Set("state", 1).Set("username", srpUsername))
	if err != nil {
		return err
	}
	if err := c.send(start, 4, commandAuth); err != nil {
		return err
	}
	h, body, err := c.recv()
	if err != nil {
		return err
	}
	if h.status != 0 || len(body) == 0 {
		return fmt.Errorf("acp: SRP challenge failed with status %d", h.status)
	}
	v, err := Unmarshal(body)
	if err != nil {
		return err
	}
	d, ok := v.(*Dict)
	if !ok {
		return errors.New("acp: SRP challenge isn't a dictionary")
	}
	var ch srpChallenge
	for key, dst := range map[string]*[]byte{"modulus": &ch.modulus, "generator": &ch.generator, "salt": &ch.salt, "publicKey": &ch.serverPublic} {
		if *dst, err = bytesField(d, key); err != nil {
			return err
		}
	}
	res, err := clientProof(srpUsername, password, ch, random)
	if err != nil {
		return err
	}
	requestIV := make([]byte, 16)
	if _, err := io.ReadFull(random, requestIV); err != nil {
		return err
	}
	answer, err := Marshal(NewDict().
		Set("iv", requestIV).
		Set("publicKey", res.publicKey).
		Set("state", 3).
		Set("response", res.proof))
	if err != nil {
		return err
	}
	if err := c.send(answer, 4, commandAuth); err != nil {
		return err
	}
	h, body, err = c.recv()
	if err != nil {
		return err
	}
	if h.status != 0 || len(body) == 0 {
		// The base station refuses a wrong password here.
		return fmt.Errorf("%w (status %d)", ErrAuthentication, h.status)
	}
	v, err = Unmarshal(body)
	if err != nil {
		return err
	}
	d, ok = v.(*Dict)
	if !ok {
		return errors.New("acp: SRP answer isn't a dictionary")
	}
	responseIV, err := bytesField(d, "iv")
	if err != nil || len(responseIV) != 16 {
		return errors.New("acp: SRP answer lacks a 16-byte IV")
	}
	requestKey, err := pbkdf2.Key(sha1.New, string(res.sessionKey), requestSalt, 5, 16)
	if err != nil {
		return err
	}
	responseKey, err := pbkdf2.Key(sha1.New, string(res.sessionKey), responseSalt, 7, 16)
	if err != nil {
		return err
	}
	return c.encrypt(requestKey, responseKey, requestIV, responseIV)
}

// ErrAuthentication is returned when the base station refuses the password.
var ErrAuthentication = errors.New("acp: the base station refused the password, or is refusing sign-ins for now")
