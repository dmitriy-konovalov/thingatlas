// Command pilotload drives the pilot-scale profile through the public HTTPS
// interface of a hosted stand. It creates independent identities, delivers one
// commercial snapshot per owner, seeds collections, items and attachments, then
// measures list, search and save latency while another collection uploads
// attachments and builds an export.
//
// This is stand tooling, not production code. It talks to a local stand whose
// HTTPS certificate is generated for the run.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type config struct {
	profile       string
	baseURL       string
	keycloakURL   string
	realm         string
	issuer        string
	instanceID    string
	commercial    string
	serviceToken  string
	adminUser     string
	adminPassword string
	households    int
	users         int
	items         int
	attachmentMiB int
	attachmentKiB int
	concurrency   int
	rounds        int
	reportPath    string
}

type result struct {
	Profile             string             `json:"profile"`
	Households          int                `json:"households"`
	Users               int                `json:"users"`
	ItemsPerHousehold   int                `json:"itemsPerHousehold"`
	AttachmentMiB       int                `json:"attachmentMiBPerHousehold"`
	Concurrency         int                `json:"concurrency"`
	DurationSeconds     float64            `json:"durationSeconds"`
	SeededItems         int                `json:"seededItems"`
	SeededAttachmentMiB int                `json:"seededAttachmentMiB"`
	Operations          map[string]opStats `json:"operations"`
	Background          backgroundStats    `json:"background"`
	Passed              bool               `json:"passed"`
	ThresholdMillis     float64            `json:"thresholdMillis"`
}

type opStats struct {
	Samples int     `json:"samples"`
	P50Ms   float64 `json:"p50Ms"`
	P95Ms   float64 `json:"p95Ms"`
	MaxMs   float64 `json:"maxMs"`
}

type backgroundStats struct {
	Uploads      int `json:"uploads"`
	UploadErrors int `json:"uploadErrors"`
	Exports      int `json:"exports"`
	ExportBusy   int `json:"exportBusy"`
	QueueFull    int `json:"queueFull"`
}

// standDialAddress resolves *.localhost to loopback for host-side stand
// clients, like curl and the browser DNS hook. Some runners do not map
// wildcard localhost names in every resolver; the request URL and TLS SNI stay
// unchanged so Caddy still routes by hostname.
func standDialAddress(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return addr
}

var (
	insecure = &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, // stand-local CA
			MaxIdleConns:        200,
			MaxIdleConnsPerHost: 200,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, standDialAddress(addr))
			},
		},
		Timeout: 2 * time.Minute,
	}
)

func main() {
	cfg := parseFlags()
	if err := run(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "pilot load failed: %v\n", err)
		os.Exit(1)
	}
}

func parseFlags() config {
	profile := flag.String("profile", "smoke", "smoke or full")
	cfg := config{}
	flag.StringVar(&cfg.baseURL, "base", envOr("E2E_BASE_URL", "https://localhost:9443"), "core HTTPS origin")
	flag.StringVar(&cfg.keycloakURL, "keycloak", envOr("THINGATLAS_KEYCLOAK_URL", "https://keycloak.localhost:9443"), "Keycloak HTTPS origin")
	flag.StringVar(&cfg.realm, "realm", envOr("THINGATLAS_IDENTITY_REALM", "thingatlas-identity-test"), "identity realm")
	flag.StringVar(&cfg.issuer, "issuer", os.Getenv("THINGATLAS_ISSUER"), "OIDC issuer")
	flag.StringVar(&cfg.instanceID, "instance", os.Getenv("THINGATLAS_CLOUD_INSTANCE_ID"), "cloud instance ID")
	flag.StringVar(&cfg.commercial, "commercial-token", os.Getenv("THINGATLAS_CLOUD_COMMERCIAL_TOKEN"), "commercial delivery token")
	flag.StringVar(&cfg.serviceToken, "service-token", os.Getenv("THINGATLAS_CLOUD_SERVICE_TOKEN"), "lifecycle service token")
	flag.StringVar(&cfg.adminUser, "admin-user", "admin", "Keycloak administrator username")
	flag.StringVar(&cfg.adminPassword, "admin-password", os.Getenv("THINGATLAS_KEYCLOAK_ADMIN_PASSWORD"), "Keycloak administrator password")
	flag.IntVar(&cfg.households, "households", 20, "owner households")
	flag.IntVar(&cfg.users, "users", 50, "identities")
	flag.IntVar(&cfg.items, "items", 1000, "items per household")
	flag.IntVar(&cfg.attachmentMiB, "attachment-mib", 1024, "original attachment bytes per household in MiB")
	flag.IntVar(&cfg.attachmentKiB, "attachment-kib", 1024, "size of one uploaded attachment in KiB")
	flag.IntVar(&cfg.concurrency, "concurrency", 10, "concurrent clients")
	flag.IntVar(&cfg.rounds, "rounds", 30, "measurement rounds per concurrent client")
	flag.StringVar(&cfg.reportPath, "report", "", "write the JSON result here")
	flag.Parse()
	cfg.profile = *profile

	if *profile == "smoke" {
		cfg.households = 2
		cfg.users = 5
		cfg.items = 100
		cfg.attachmentMiB = 8
		cfg.attachmentKiB = 1024
		cfg.rounds = 20
	}
	if *profile != "smoke" && *profile != "full" {
		fail("profile must be smoke or full")
	}
	if *profile == "full" {
		// Fewer, larger originals keep the 1 GiB per household target without
		// turning the run into tens of thousands of tiny uploads.
		cfg.attachmentKiB = 8192
	}
	if cfg.issuer == "" || cfg.instanceID == "" || cfg.commercial == "" || cfg.adminPassword == "" {
		fail("issuer, instance, commercial token and admin password are required")
	}
	if cfg.users < cfg.households {
		cfg.users = cfg.households
	}
	return cfg
}

func run(cfg config) error {
	started := time.Now()
	auth := &authenticator{cfg: cfg}
	adminToken, err := auth.adminToken()
	if err != nil {
		return fmt.Errorf("keycloak admin token: %w", err)
	}

	users := make([]identity, cfg.users)
	runID := time.Now().UnixNano()
	for i := range users {
		email := fmt.Sprintf("pilot-load-%d-%02d@example.test", runID, i)
		id, err := auth.ensureUser(adminToken, email)
		if err != nil {
			return fmt.Errorf("create identity %s: %w", email, err)
		}
		users[i] = identity{email: email, subject: id}
	}

	fmt.Printf("==> sign in %d identities through the provider\n", len(users))
	tokens := make([]string, len(users))
	errs := make(chan error, len(users))
	var wg sync.WaitGroup
	var sem = make(chan struct{}, cfg.concurrency)
	for i := range users {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			token, err := auth.login(users[i].email, cfg.adminPassword)
			if err != nil {
				errs <- fmt.Errorf("%s: %w", users[i].email, err)
				return
			}
			tokens[i] = token
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		return err
	}

	fmt.Printf("==> deliver a commercial snapshot for %d owners\n", cfg.households)
	for i := 0; i < cfg.households; i++ {
		if err := auth.deliverSnapshot(users[i], 1); err != nil {
			return fmt.Errorf("snapshot for %s: %w", users[i].email, err)
		}
	}

	collections := make([]collection, cfg.households)
	seedErrs := make(chan error, cfg.households)
	var seedWG sync.WaitGroup
	seedSem := make(chan struct{}, cfg.concurrency)
	for i := 0; i < cfg.households; i++ {
		seedWG.Add(1)
		go func(i int) {
			defer seedWG.Done()
			col, err := seedHousehold(cfg, seedSem, tokens[i], users[i], i, cfg.items, cfg.attachmentMiB, cfg.attachmentKiB)
			if err != nil {
				seedErrs <- fmt.Errorf("household %d: %w", i, err)
				return
			}
			collections[i] = col
		}(i)
	}
	seedWG.Wait()
	close(seedErrs)
	for err := range seedErrs {
		return err
	}

	totalItems := 0
	totalMiB := 0
	for _, col := range collections {
		totalItems += len(col.items)
		totalMiB += col.attachmentMiB
	}
	fmt.Printf("==> seeded %d items and %d MiB of attachments\n", totalItems, totalMiB)

	// The measured collection must stay responsive while a second collection
	// uploads attachments and builds an export.
	stop := make(chan struct{})
	backgroundDone := make(chan backgroundStats, 1)
	go func() {
		backgroundDone <- backgroundLoad(cfg, tokens[1], collections[1], stop)
	}()

	fmt.Printf("==> measure list, search and save at concurrency %d\n", cfg.concurrency)
	samples, err := measure(cfg, tokens[0], collections[0])
	if err != nil {
		close(stop)
		return err
	}
	close(stop)
	background := <-backgroundDone

	report := buildResult(cfg, totalItems, totalMiB, samples, background, time.Since(started))
	writeReport(cfg.reportPath, report)
	printResult(report)
	if !report.Passed {
		return errors.New("p95 exceeded the one-second server target")
	}
	return nil
}

type identity struct {
	email   string
	subject string
}

type collection struct {
	id            string
	entityType    string
	items         []string
	attachmentMiB int
}

func seedHousehold(cfg config, sem chan struct{}, token string, user identity, index, items, attachmentMiB, attachmentKiB int) (collection, error) {
	col := collection{}
	created, err := apiJSON(insecure, http.MethodPost, cfg.baseURL+"/api/v1/groups", token, "", map[string]string{
		"name": fmt.Sprintf("Pilot household %02d", index),
	}, http.StatusCreated)
	if err != nil {
		return col, fmt.Errorf("create collection: %w", err)
	}
	col.id = stringField(created, "id")
	if col.id == "" {
		return col, errors.New("collection response has no id")
	}

	typeBody, err := apiJSON(insecure, http.MethodPost, cfg.baseURL+"/api/v1/entity-types", token, col.id, map[string]string{
		"name": "Pilot item",
	}, http.StatusCreated)
	if err != nil {
		return col, fmt.Errorf("create entity type: %w", err)
	}
	col.entityType = stringField(typeBody, "id")

	ids := make([]string, items)
	errs := make(chan error, items)
	var wg sync.WaitGroup
	for i := 0; i < items; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			body, err := apiJSON(insecure, http.MethodPost, cfg.baseURL+"/api/v1/entities", token, col.id, map[string]string{
				"name":         fmt.Sprintf("Pilot item %04d", i),
				"entityTypeId": col.entityType,
			}, http.StatusCreated)
			if err != nil {
				errs <- fmt.Errorf("item %d: %w", i, err)
				return
			}
			ids[i] = stringField(body, "id")
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		return col, err
	}
	for i, id := range ids {
		if id == "" {
			return col, fmt.Errorf("item %d was not created", i)
		}
	}
	col.items = ids

	attachments := (attachmentMiB * 1024) / max(attachmentKiB, 1)
	if attachments > len(col.items) {
		attachments = len(col.items)
	}
	uploadErrs := make(chan error, attachments)
	var uploadWG sync.WaitGroup
	for i := 0; i < attachments; i++ {
		uploadWG.Add(1)
		go func(i int) {
			defer uploadWG.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if err := uploadAttachment(insecure, cfg.baseURL, token, col.id, col.items[i], attachmentKiB, i); err != nil {
				uploadErrs <- fmt.Errorf("attachment %d: %w", i, err)
			}
		}(i)
	}
	uploadWG.Wait()
	close(uploadErrs)
	for err := range uploadErrs {
		return col, err
	}
	col.attachmentMiB = (attachments * attachmentKiB) / 1024
	return col, nil
}

func measure(cfg config, token string, col collection) (map[string][]time.Duration, error) {
	out := map[string][]time.Duration{"list": {}, "search": {}, "save": {}}
	var mu sync.Mutex
	errs := make(chan error, cfg.concurrency*cfg.rounds)
	var wg sync.WaitGroup
	var sem = make(chan struct{}, cfg.concurrency)
	for worker := 0; worker < cfg.concurrency; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			client := insecure
			for round := 0; round < cfg.rounds; round++ {
				item := col.items[(worker*cfg.rounds+round)%len(col.items)]

				started := time.Now()
				if err := apiOK(client, http.MethodGet, cfg.baseURL+"/api/v1/entities?page=1&pageSize=50", token, col.id, http.StatusOK); err != nil {
					errs <- fmt.Errorf("list: %w", err)
					return
				}
				mu.Lock()
				out["list"] = append(out["list"], time.Since(started))
				mu.Unlock()

				started = time.Now()
				if err := apiOK(client, http.MethodGet, cfg.baseURL+"/api/v1/entities?q=Pilot", token, col.id, http.StatusOK); err != nil {
					errs <- fmt.Errorf("search: %w", err)
					return
				}
				mu.Lock()
				out["search"] = append(out["search"], time.Since(started))
				mu.Unlock()

				started = time.Now()
				if _, err := apiJSON(client, http.MethodPatch, cfg.baseURL+"/api/v1/entities/"+item, token, col.id, map[string]string{
					"name": fmt.Sprintf("Pilot item save %d-%d", worker, round),
				}, http.StatusOK); err != nil {
					errs <- fmt.Errorf("save: %w", err)
					return
				}
				mu.Lock()
				out["save"] = append(out["save"], time.Since(started))
				mu.Unlock()
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		return nil, err
	}
	return out, nil
}

// backgroundLoad keeps a second collection busy while the measured collection
// serves list, search and save. Uploads are capped so the run does not write
// the whole disk; a short pause spreads them across the measurement window.
func backgroundLoad(cfg config, token string, col collection, stop <-chan struct{}) backgroundStats {
	const uploadLimit = 40

	var stats backgroundStats
	var mu sync.Mutex
	var wg sync.WaitGroup
	var uploads atomic.Int64
	lastExport := time.Time{}

	for worker := 0; worker < cfg.concurrency; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			round := 0
			for {
				select {
				case <-stop:
					return
				default:
				}

				if uploads.Add(1) <= uploadLimit {
					item := col.items[(worker*7+round)%len(col.items)]
					err := uploadAttachment(insecure, cfg.baseURL, token, col.id, item, cfg.attachmentKiB, 1_000_000+round)
					mu.Lock()
					if err != nil {
						stats.UploadErrors++
					} else {
						stats.Uploads++
					}
					mu.Unlock()
				}
				round++
				time.Sleep(50 * time.Millisecond)

				mu.Lock()
				due := time.Since(lastExport) > 2*time.Second
				if due {
					lastExport = time.Now()
				}
				mu.Unlock()
				if due {
					status, err := apiStatus(insecure, http.MethodPost, cfg.baseURL+"/api/v1/group/exports", token, col.id, nil, "")
					mu.Lock()
					switch {
					case err == nil && status == http.StatusAccepted:
						stats.Exports++
					case err == nil && status == http.StatusConflict:
						stats.ExportBusy++
					case err == nil && status == http.StatusTooManyRequests:
						stats.QueueFull++
					}
					mu.Unlock()
				}
			}
		}(worker)
	}
	wg.Wait()
	return stats
}

func uploadAttachment(client *http.Client, base, token, collection, item string, kib, variant int) error {
	payload := make([]byte, kib*1024)
	if _, err := rand.Read(payload); err != nil {
		return err
	}
	boundary := fmt.Sprintf("pilot-load-%d", variant)
	var body bytes.Buffer
	fmt.Fprintf(&body, "--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=\"pilot-%d.bin\"\r\nContent-Type: application/octet-stream\r\n\r\n", boundary, variant)
	body.Write(payload)
	fmt.Fprintf(&body, "\r\n--%s\r\nContent-Disposition: form-data; name=\"name\"\r\n\r\npilot-%d.bin\r\n", boundary, variant)
	fmt.Fprintf(&body, "--%s\r\nContent-Disposition: form-data; name=\"type\"\r\n\r\nattachment\r\n", boundary)
	fmt.Fprintf(&body, "--%s--\r\n", boundary)

	request, err := http.NewRequest(http.MethodPost, base+"/api/v1/entities/"+item+"/attachments", &body)
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("X-Tenant", collection)
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return fmt.Errorf("upload returned %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	_, _ = io.Copy(io.Discard, response.Body)
	return nil
}

type authenticator struct {
	cfg config
}

func (a *authenticator) adminToken() (string, error) {
	form := url.Values{
		"grant_type": {"password"},
		"client_id":  {"admin-cli"},
		"username":   {a.cfg.adminUser},
		"password":   {a.cfg.adminPassword},
	}
	body, status, err := formRequest(insecure, a.cfg.keycloakURL+"/realms/master/protocol/openid-connect/token", form, "")
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned %d: %s", status, body)
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &token); err != nil {
		return "", err
	}
	return token.AccessToken, nil
}

func (a *authenticator) ensureUser(adminToken, email string) (string, error) {
	existing, err := a.findUser(adminToken, email)
	if err != nil {
		return "", err
	}
	if existing != "" {
		return existing, a.assignRole(adminToken, existing)
	}

	payload := map[string]any{
		"username":      email,
		"email":         email,
		"emailVerified": true,
		"enabled":       true,
		"firstName":     "Pilot",
		"lastName":      "Load",
		"credentials": []map[string]any{{
			"type":      "password",
			"value":     a.cfg.adminPassword,
			"temporary": false,
		}},
	}
	body, _ := json.Marshal(payload)
	request, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/admin/realms/%s/users", a.cfg.keycloakURL, a.cfg.realm), bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+adminToken)
	request.Header.Set("Content-Type", "application/json")
	response, err := insecure.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	message, _ := io.ReadAll(io.LimitReader(response.Body, 512))
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusConflict {
		return "", fmt.Errorf("create user returned %d: %s", response.StatusCode, message)
	}
	id, err := a.findUser(adminToken, email)
	if err != nil || id == "" {
		return "", fmt.Errorf("created user %s not found: %v", email, err)
	}
	return id, a.assignRole(adminToken, id)
}

func (a *authenticator) findUser(adminToken, email string) (string, error) {
	endpoint := fmt.Sprintf("%s/admin/realms/%s/users?exact=true&username=%s", a.cfg.keycloakURL, a.cfg.realm, url.QueryEscape(email))
	request, _ := http.NewRequest(http.MethodGet, endpoint, nil)
	request.Header.Set("Authorization", "Bearer "+adminToken)
	response, err := insecure.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("user lookup returned %d", response.StatusCode)
	}
	var users []struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(response.Body).Decode(&users); err != nil {
		return "", err
	}
	if len(users) == 0 {
		return "", nil
	}
	return users[0].ID, nil
}

func (a *authenticator) assignRole(adminToken, userID string) error {
	roleURL := fmt.Sprintf("%s/admin/realms/%s/roles/registration_complete", a.cfg.keycloakURL, a.cfg.realm)
	request, _ := http.NewRequest(http.MethodGet, roleURL, nil)
	request.Header.Set("Authorization", "Bearer "+adminToken)
	response, err := insecure.Do(request)
	if err != nil {
		return err
	}
	var role struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(response.Body).Decode(&role); err != nil {
		response.Body.Close()
		return err
	}
	response.Body.Close()

	body, _ := json.Marshal([]map[string]string{{"id": role.ID, "name": role.Name}})
	endpoint := fmt.Sprintf("%s/admin/realms/%s/users/%s/role-mappings/realm", a.cfg.keycloakURL, a.cfg.realm, userID)
	request, _ = http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+adminToken)
	request.Header.Set("Content-Type", "application/json")
	response, err = insecure.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("role mapping returned %d", response.StatusCode)
	}
	return nil
}

// login performs the ordinary authorization code flow through the provider's
// form. Both clients are part of the stand; nothing about the core session is
// faked.
func (a *authenticator) login(email, password string) (string, error) {
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Transport: insecure.Transport, Timeout: 2 * time.Minute}

	response, err := client.Get(a.cfg.baseURL + "/api/v1/users/login/oidc")
	if err != nil {
		return "", err
	}
	page, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	if err != nil {
		return "", err
	}
	action := loginFormAction(string(page))
	if action == "" {
		return "", errors.New("provider login form not found")
	}
	form := url.Values{
		"username":     {email},
		"password":     {password},
		"credentialId": {""},
	}
	response, err = client.PostForm(action, form)
	if err != nil {
		return "", err
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()

	base, _ := url.Parse(a.cfg.baseURL)
	for _, cookie := range jar.Cookies(base) {
		if cookie.Name == "hb.auth.token" {
			return cookie.Value, nil
		}
	}
	return "", errors.New("core session cookie not issued")
}

func loginFormAction(page string) string {
	form := regexp.MustCompile(`(?is)<form[^>]*id="kc-form-login"[^>]*>`)
	tag := form.FindString(page)
	if tag == "" {
		return ""
	}
	action := regexp.MustCompile(`(?is)action="([^"]+)"`).FindStringSubmatch(tag)
	if len(action) != 2 {
		return ""
	}
	return strings.ReplaceAll(action[1], "&amp;", "&")
}

func (a *authenticator) deliverSnapshot(user identity, revision int) error {
	snapshot := map[string]any{
		"version":    1,
		"instanceId": a.cfg.instanceID,
		"customerKey": map[string]string{
			"iss": a.cfg.issuer,
			"sub": user.subject,
		},
		"revision":  revision,
		"issuedAt":  timestamp(time.Now().Add(-time.Minute)),
		"expiresAt": timestamp(time.Now().Add(55 * time.Minute)),
		"ownedCollections": map[string]any{
			"status":               "enabled",
			"features":             []string{},
			"requiredRestrictions": map[string]string{},
			"collectionSlots":      10,
			"limits": map[string]int{
				"items":           5000,
				"attachmentBytes": 4 * 1024 * 1024 * 1024,
			},
		},
		"personalCapabilities": map[string]any{
			"status":               "enabled",
			"features":             []string{},
			"requiredRestrictions": map[string]string{},
		},
	}
	body, _ := json.Marshal(snapshot)
	request, _ := http.NewRequest(http.MethodPut, a.cfg.baseURL+"/api/service/v1/commercial-snapshots", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+a.cfg.commercial)
	request.Header.Set("Content-Type", "application/json")
	response, err := insecure.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return fmt.Errorf("delivery returned %d: %s", response.StatusCode, message)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	return nil
}

func apiJSON(client *http.Client, method, endpoint, token, collection string, payload any, want int) (map[string]any, error) {
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}
	response, err := apiRaw(client, method, endpoint, token, collection, body, "application/json")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	if response.StatusCode != want {
		return nil, fmt.Errorf("%s %s returned %d: %s", method, endpoint, response.StatusCode, strings.TrimSpace(string(raw)))
	}
	out := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func apiOK(client *http.Client, method, endpoint, token, collection string, want int) error {
	status, err := apiStatus(client, method, endpoint, token, collection, nil, "")
	if err != nil {
		return err
	}
	if status != want {
		return fmt.Errorf("%s %s returned %d", method, endpoint, status)
	}
	return nil
}

func apiStatus(client *http.Client, method, endpoint, token, collection string, body []byte, contentType string) (int, error) {
	response, err := apiRaw(client, method, endpoint, token, collection, body, contentType)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return response.StatusCode, nil
}

func apiRaw(client *http.Client, method, endpoint, token, collection string, body []byte, contentType string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequest(method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if collection != "" {
		request.Header.Set("X-Tenant", collection)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	return response, nil
}

func formRequest(client *http.Client, endpoint string, form url.Values, token string) ([]byte, int, error) {
	request, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	return body, response.StatusCode, nil
}

func buildResult(cfg config, items, attachmentMiB int, samples map[string][]time.Duration, background backgroundStats, took time.Duration) result {
	report := result{
		Profile:             cfg.profile,
		Households:          cfg.households,
		Users:               cfg.users,
		ItemsPerHousehold:   cfg.items,
		AttachmentMiB:       cfg.attachmentMiB,
		Concurrency:         cfg.concurrency,
		DurationSeconds:     took.Seconds(),
		SeededItems:         items,
		SeededAttachmentMiB: attachmentMiB,
		Operations:          map[string]opStats{},
		Background:          background,
		ThresholdMillis:     1000,
		Passed:              true,
	}
	for _, name := range []string{"list", "search", "save"} {
		stats := statsOf(samples[name])
		report.Operations[name] = stats
		if stats.P95Ms > report.ThresholdMillis {
			report.Passed = false
		}
	}
	return report
}

func statsOf(samples []time.Duration) opStats {
	if len(samples) == 0 {
		return opStats{}
	}
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	ms := func(d time.Duration) float64 { return math.Round(float64(d.Microseconds())/10) / 100 }
	pick := func(ratio float64) float64 {
		index := int(math.Ceil(float64(len(sorted))*ratio)) - 1
		if index < 0 {
			index = 0
		}
		if index >= len(sorted) {
			index = len(sorted) - 1
		}
		return ms(sorted[index])
	}
	return opStats{
		Samples: len(sorted),
		P50Ms:   pick(0.50),
		P95Ms:   pick(0.95),
		MaxMs:   ms(sorted[len(sorted)-1]),
	}
}

func writeReport(path string, report result) {
	if path == "" {
		return
	}
	body, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(path, append(body, '\n'), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "write report: %v\n", err)
	}
}

func printResult(report result) {
	fmt.Printf("\nPilot load profile: %s\n", report.Profile)
	fmt.Printf("  identities: %d, households: %d, items: %d, attachments: %d MiB\n\n",
		report.Users, report.Households, report.SeededItems, report.SeededAttachmentMiB)
	fmt.Printf("  %-8s %8s %8s %8s\n", "op", "p50 ms", "p95 ms", "max ms")
	for _, name := range []string{"list", "search", "save"} {
		stats := report.Operations[name]
		fmt.Printf("  %-8s %8.1f %8.1f %8.1f\n", name, stats.P50Ms, stats.P95Ms, stats.MaxMs)
	}
	fmt.Printf("\n  background uploads: %d (%d errors), exports accepted: %d, collection busy: %d, queue full: %d\n",
		report.Background.Uploads, report.Background.UploadErrors, report.Background.Exports,
		report.Background.ExportBusy, report.Background.QueueFull)
	fmt.Printf("  elapsed: %.1fs, p95 target %.0f ms, passed: %t\n",
		report.DurationSeconds, report.ThresholdMillis, report.Passed)
}

func stringField(body map[string]any, key string) string {
	value, _ := body[key].(string)
	return value
}

func timestamp(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05Z")
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(2)
}
