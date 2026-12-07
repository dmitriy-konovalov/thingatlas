// Command gateway is the stand's controllable back-channel delivery gate.
//
// Keycloak registers this service instead of the application's back-channel
// endpoint, so a scenario can drop delivery and prove that the bounded
// introspection lease still ends access. With delivery enabled it is a plain
// reverse proxy; the application still validates every signed logout token.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sync"
)

type target struct {
	upstream string
	proxy    *httputil.ReverseProxy

	delivered int
	dropped   int
}

type state struct {
	mu      sync.Mutex
	targets map[string]*target
	drop    map[string]bool
}

func newTarget(name, upstream string) *target {
	parsed, err := url.Parse(upstream)
	if err != nil {
		log.Fatalf("invalid %s upstream %q: %v", name, upstream, err)
	}
	proxy := httputil.NewSingleHostReverseProxy(parsed)
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		// Keycloak registers /core or /client as the delivery path. The
		// application expects its own fixed back-channel path, so replace
		// the whole upstream path instead of joining the two.
		req.URL.Path = parsed.Path
		req.URL.RawQuery = ""
	}
	return &target{upstream: upstream, proxy: proxy}
}

func main() {
	state := &state{drop: map[string]bool{}, targets: map[string]*target{
		"core":   newTarget("core", env("CORE_BACKCHANNEL_URL", "http://core:7745/api/v1/users/login/oidc/backchannel-logout")),
		"client": newTarget("client", env("CLIENT_BACKCHANNEL_URL", "http://testclient:8080/backchannel-logout")),
	}}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("/test/state", state.handleState)
	mux.HandleFunc("/test/delivery", state.handleDelivery)
	for name, t := range state.targets {
		name, t := name, t
		mux.HandleFunc("/"+name, state.handleDeliver(name, t))
	}

	addr := ":" + env("PORT", "8080")
	log.Printf("back-channel gateway listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func (s *state) handleDeliver(name string, t *target) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.mu.Lock()
		drop := s.drop[name]
		if drop {
			t.dropped++
		} else {
			t.delivered++
		}
		s.mu.Unlock()
		if drop {
			// A controlled loss still looks like a delivery attempt; the
			// provider records the failure and may retry.
			http.Error(w, "controlled back-channel loss", http.StatusServiceUnavailable)
			return
		}
		t.proxy.ServeHTTP(w, r)
	}
}

type deliveryRequest struct {
	Core   *bool `json:"core"`
	Client *bool `json:"client"`
}

func (s *state) handleDelivery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body deliveryRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if body.Core != nil {
		s.drop["core"] = *body.Core
	}
	if body.Client != nil {
		s.drop["client"] = *body.Client
	}
	s.mu.Unlock()
	s.handleState(w, r)
}

func (s *state) handleState(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]any{"drop": s.drop, "targets": map[string]map[string]int{}}
	for name, t := range s.targets {
		out["targets"].(map[string]map[string]int)[name] = map[string]int{
			"delivered": t.delivered,
			"dropped":   t.dropped,
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
