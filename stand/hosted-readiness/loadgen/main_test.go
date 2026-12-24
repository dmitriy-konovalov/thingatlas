package main

import "testing"

func TestStandDialAddress(t *testing.T) {
	tests := map[string]string{
		"keycloak.localhost:24638": "127.0.0.1:24638",
		"client.localhost:8443":    "127.0.0.1:8443",
		"localhost:9443":           "127.0.0.1:9443",
		"127.0.0.1:18081":          "127.0.0.1:18081",
		"example.test:443":         "example.test:443",
		"not-an-address":           "not-an-address",
	}
	for input, want := range tests {
		if got := standDialAddress(input); got != want {
			t.Errorf("standDialAddress(%q) = %q, want %q", input, got, want)
		}
	}
}
