// SPDX-License-Identifier: MPL-2.0

package acp

import (
	"context"
	"errors"
	"os"
	"testing"
)

// TestLiveRead signs in to a real base station and reads properties, which
// changes nothing. It runs only with AIRPORT_LIVE=1, AIRPORT_HOST and
// AIRPORT_PASSWORD set.
func TestLiveRead(t *testing.T) {
	if os.Getenv("AIRPORT_LIVE") != "1" {
		t.Skip("set AIRPORT_LIVE=1, AIRPORT_HOST and AIRPORT_PASSWORD to read a real base station")
	}
	ctx := context.Background()
	cl := &Client{Host: os.Getenv("AIRPORT_HOST"), Password: os.Getenv("AIRPORT_PASSWORD")}
	s, err := cl.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	values, failures, err := s.ReadProperties(ctx, "syNm", "waIP", "laIP", "raDS", "raNA", "WiFi", "bsRM")
	// Closed before the wrong password's sign-in below, which waits for it.
	_ = s.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"syNm", "waIP", "laIP", "raDS", "raNA", "WiFi"} {
		if _, ok := values[n]; !ok {
			t.Errorf("%s wasn't read: %v", n, failures[n])
		}
	}
	var pe *PropertyError
	if err := failures["bsRM"]; !errors.As(err, &pe) {
		t.Errorf("bsRM: want a property error, got %v", err)
	}
	if _, err := Unmarshal(values["WiFi"]); err != nil {
		t.Errorf("WiFi: %v", err)
	}
	t.Logf("syNm %q, waIP % x, laIP % x, raDS %x, raNA %x", values["syNm"], values["waIP"], values["laIP"], values["raDS"], values["raNA"])

	// A wrong password is refused.
	bad := &Client{Host: cl.Host, Password: cl.Password + "-wrong"}
	if _, err := bad.Open(ctx); !errors.Is(err, ErrAuthentication) {
		t.Errorf("wrong password: want ErrAuthentication, got %v", err)
	}
}
