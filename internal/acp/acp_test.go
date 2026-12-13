// SPDX-License-Identifier: MPL-2.0

package acp

import (
	"bytes"
	"crypto/pbkdf2"
	"crypto/sha1" //nolint:gosec // AppleSRP's SRP-6a is defined over SHA-1
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// vectors are computed by airport-utility's Python backend, the port's
// oracle, from fixed public inputs: tools/acp_vectors.py writes them.
type vectors struct {
	SRP struct {
		Modulus, Generator, Salt, ServerPublic string
		Username, Password, Random             string
		PublicKey, Proof, SessionKey           string
		RequestKey, ResponseKey                string
	}
	CFB0   string
	Header string
}

func loadVectors(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	var v vectors
	var s map[string]string
	if err := json.Unmarshal(m["srp"], &s); err != nil {
		t.Fatal(err)
	}
	v.SRP.Modulus, v.SRP.Generator, v.SRP.Salt, v.SRP.ServerPublic = s["modulus"], s["generator"], s["salt"], s["server_public"]
	v.SRP.Username, v.SRP.Password, v.SRP.Random = s["username"], s["password"], s["random"]
	v.SRP.PublicKey, v.SRP.Proof, v.SRP.SessionKey = s["public_key"], s["proof"], s["session_key"]
	v.SRP.RequestKey, v.SRP.ResponseKey = s["request_key"], s["response_key"]
	_ = json.Unmarshal(m["cfb0"], &v.CFB0)
	_ = json.Unmarshal(m["header"], &v.Header)
	return v
}

func decodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSRPMatchesOracle(t *testing.T) {
	v := loadVectors(t).SRP
	res, err := clientProof(v.Username, v.Password, srpChallenge{
		modulus:      decodeHex(t, v.Modulus),
		generator:    decodeHex(t, v.Generator),
		salt:         decodeHex(t, v.Salt),
		serverPublic: decodeHex(t, v.ServerPublic),
	}, bytes.NewReader(decodeHex(t, v.Random)))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name      string
		got, want []byte
	}{
		{"public key", res.publicKey, decodeHex(t, v.PublicKey)},
		{"proof", res.proof, decodeHex(t, v.Proof)},
		{"session key", res.sessionKey, decodeHex(t, v.SessionKey)},
	} {
		if !bytes.Equal(c.got, c.want) {
			t.Errorf("%s = %x, want %x", c.name, c.got, c.want)
		}
	}
	req, _ := pbkdf2.Key(sha1.New, string(res.sessionKey), requestSalt, 5, 16)
	resp, _ := pbkdf2.Key(sha1.New, string(res.sessionKey), responseSalt, 7, 16)
	if hex.EncodeToString(req) != v.RequestKey || hex.EncodeToString(resp) != v.ResponseKey {
		t.Errorf("derived keys %x %x, want %s %s", req, resp, v.RequestKey, v.ResponseKey)
	}
}

func TestCFB0MatchesOracle(t *testing.T) {
	want := decodeHex(t, loadVectors(t).CFB0)
	d := NewDict().
		Set("state", Int{1, 1}).
		Set("username", "admin").
		Set("flag", true).
		Set("off", false).
		Set("small", []byte{1, 2, 3}).
		Set("blob", func() []byte {
			b := make([]byte, 40)
			for i := range b {
				b[i] = byte(i)
			}
			return b
		}()).
		Set("wide", Int{70000, 4}).
		Set("list", []any{Int{5, 1}, "x", NewDict().Set("nested", Int{300, 2})})
	got, err := Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Marshal = %x\nwant      %x", got, want)
	}
	// Decoding and encoding again gives the same bytes.
	back, err := Unmarshal(want)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, want) {
		t.Fatalf("round trip = %x\nwant         %x", again, want)
	}
}

func TestHeaderMatchesOracle(t *testing.T) {
	want := decodeHex(t, loadVectors(t).Header)
	got := makeHeader([]byte("hello"), 4, commandAuth, defaultClientToken, 5)
	if !bytes.Equal(got, want) {
		t.Fatalf("header = %x\nwant     %x", got, want)
	}
	h, err := parseHeader(got)
	if err != nil || h.bodySize != 5 || h.flags != 4 || h.command != commandAuth {
		t.Fatalf("parseHeader = %+v, %v", h, err)
	}
}

func TestUnmarshalRejectsTruncation(t *testing.T) {
	want := decodeHex(t, loadVectors(t).CFB0)
	for _, n := range []int{0, 4, 5, len(want) / 2, len(want) - 1} {
		if _, err := Unmarshal(want[:n]); err == nil {
			t.Errorf("Unmarshal of %d bytes succeeded", n)
		}
	}
}
