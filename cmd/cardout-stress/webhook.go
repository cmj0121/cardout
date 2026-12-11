package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/cmj0121/cardout/internal/e2ekit"
	"github.com/jackc/pgx/v5"
	_ "modernc.org/sqlite"
)

const webhookName = "webhook"

// The GitHub App cardout-stress configures, and the repository its webhooks are about.
const (
	stressAppID        = 4141
	stressInstallation = 4242
	webhookOwner       = "cardout-stress"
	webhookRepo        = "webhook"
)

// webhook load: each round sends webhookDeliveries deliveries, half push and half
// pull_request, webhookWorkers at a time, then every one again, then badSignatures with a
// wrong or no signature.
var (
	webhookDeliveries = 40
	webhookWorkers    = 8
	badSignatures     = 8
)

// githubApp is the GitHub App cardout runs with: its PEM private key and webhook secret.
type githubApp struct {
	key, secret string
}

func newGitHubApp() (githubApp, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return githubApp{}, err
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return githubApp{
		key:    string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		secret: hex.EncodeToString(b),
	}, nil
}

func (a githubApp) env() []string {
	return []string{
		"CARDOUT_GITHUB_APP_ID=" + strconv.Itoa(stressAppID),
		"CARDOUT_GITHUB_APP_KEY=" + a.key,
		"CARDOUT_GITHUB_WEBHOOK_SECRET=" + a.secret,
	}
}

// linkInstallation links stressInstallation to the default workspace (id 1) by writing its row
// into the database cardout runs on, once cardout has created the schema: linking one through
// cardout takes a GitHub sign-in on github.com, which a fake GitHub cannot stand in for.
func linkInstallation(ctx context.Context, db e2ekit.Database) error {
	const insert = "INSERT INTO installations (installation_id, workspace_id, account, created_at) VALUES (%s, 1, %s, %s)"
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	var err error
	if db.Driver == "postgres" {
		var conn *pgx.Conn
		if conn, err = pgx.Connect(ctx, db.DSN); err == nil {
			defer conn.Close(ctx)
			_, err = conn.Exec(ctx, fmt.Sprintf(insert, "$1", "$2", "$3"), stressInstallation, webhookOwner, at)
		}
	} else {
		var conn *sql.DB
		if conn, err = sql.Open("sqlite", "file:"+db.DSN+"?_pragma=busy_timeout(5000)"); err == nil {
			defer conn.Close()
			_, err = conn.ExecContext(ctx, fmt.Sprintf(insert, "?", "?", "?"), stressInstallation, webhookOwner, at)
		}
	}
	if err != nil {
		return fmt.Errorf("link the GitHub App installation: %w", err)
	}
	return nil
}

// hookAnswer is cardout's answer to one webhook.
type hookAnswer struct {
	code   int
	status string // the answer's "status"
	n      int    // its "checks" (push) or "guards" (pull_request)
	took   time.Duration
}

// sendWebhook posts payload as GitHub event with delivery id, signed with secret ("" sends no
// signature).
func (c *client) sendWebhook(ctx context.Context, secret, event, delivery string, payload []byte) (hookAnswer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/webhooks/github", bytes.NewReader(payload))
	if err != nil {
		return hookAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", delivery)
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(payload)
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	t := time.Now()
	resp, err := c.hc.Do(req)
	if err != nil {
		return hookAnswer{}, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	a := hookAnswer{code: resp.StatusCode, took: time.Since(t)}
	if err != nil {
		return a, err
	}
	var out struct {
		Status string `json:"status"`
		Checks int    `json:"checks"`
		Guards int    `json:"guards"`
	}
	_ = json.Unmarshal(b, &out)
	a.status, a.n = out.Status, out.Checks+out.Guards
	return a, nil
}

// delivery is one webhook to send.
type delivery struct {
	event, id string
	payload   []byte
}

func webhookPayload(event string, number int) []byte {
	repo := map[string]any{"full_name": webhookOwner + "/" + webhookRepo, "default_branch": "main"}
	inst := map[string]any{"id": stressInstallation}
	var v map[string]any
	if event == "push" {
		v = map[string]any{"ref": "refs/heads/main", "repository": repo, "installation": inst}
	} else {
		v = map[string]any{"action": "opened", "number": number, "repository": repo, "installation": inst}
	}
	b, _ := json.Marshal(v)
	return b
}

// parallel runs fn(0..n-1), workers at a time.
func parallel(n, workers int, fn func(i int)) {
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(workers, n) {
		wg.Go(func() {
			for i := range next {
				fn(i)
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}

// runWebhook floods cardout's GitHub App webhook with signed push and pull_request deliveries,
// checks each starts its one merge check or sets its one pull request guard, that redelivering
// one is answered duplicate without being handled again, and that a bad signature is refused;
// it counts the calls cardout makes of the fake GitHub for them.
func runWebhook(ctx context.Context, t *target, rounds int) (*Scenario, error) {
	if _, err := t.c.registerRepo(ctx, webhookOwner, webhookRepo); err != nil {
		return nil, err
	}
	full := webhookOwner + "/" + webhookRepo
	calls0, statuses0 := t.gh.counts(full)
	s := &Scenario{Name: webhookName, Params: map[string]any{
		"rounds": rounds, "deliveries": webhookDeliveries, "workers": webhookWorkers, "badSignatures": badSignatures,
	}}
	var mu sync.Mutex
	var latencies []time.Duration
	pulls, duplicated, badAccepted := 0, 0, 0
	fail := func(format string, args ...any) {
		s.Errors++
		s.Failures = append(s.Failures, fmt.Sprintf(format, args...))
	}
	began := time.Now()
	for round := range rounds {
		ds := make([]delivery, webhookDeliveries)
		for i := range ds {
			ev := "push"
			if i%2 == 1 {
				ev = "pull_request"
				pulls++
			}
			n := round*webhookDeliveries + i + 1
			ds[i] = delivery{event: ev, id: fmt.Sprintf("cardout-stress-%d", n), payload: webhookPayload(ev, n)}
		}
		parallel(len(ds), webhookWorkers, func(i int) {
			d := ds[i]
			a, err := t.c.sendWebhook(ctx, t.secret, d.event, d.id, d.payload)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				fail("round %d: %s %s: %v", round+1, d.event, d.id, err)
			case a.code != http.StatusAccepted || a.status != "accepted" || a.n != 1:
				fail("round %d: %s %s answered %d %q handling %d, want 202 accepted handling 1", round+1, d.event, d.id, a.code, a.status, a.n)
			default:
				latencies = append(latencies, a.took)
			}
		})
		parallel(len(ds), webhookWorkers, func(i int) {
			d := ds[i]
			a, err := t.c.sendWebhook(ctx, t.secret, d.event, d.id, d.payload)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				fail("round %d: redelivered %s: %v", round+1, d.id, err)
			case a.code != http.StatusOK || a.status != "duplicate":
				duplicated++
				s.Failures = append(s.Failures, fmt.Sprintf("round %d: redelivered %s answered %d %q, want 200 duplicate", round+1, d.id, a.code, a.status))
			}
		})
		for i := range badSignatures {
			secret := "" // half carry no signature, half one under another secret
			if i%2 == 1 {
				secret = "not-the-secret"
			}
			id := fmt.Sprintf("cardout-stress-bad-%d-%d", round+1, i)
			a, err := t.c.sendWebhook(ctx, secret, "push", id, webhookPayload("push", 0))
			switch {
			case err != nil:
				fail("round %d: bad signature %s: %v", round+1, id, err)
			case a.code != http.StatusUnauthorized:
				badAccepted++
				s.Failures = append(s.Failures, fmt.Sprintf("round %d: bad signature %s answered %d, want 401", round+1, id, a.code))
			}
		}
	}
	s.DurationSeconds = time.Since(began).Seconds()
	calls, statuses := t.gh.counts(full)
	calls, statuses = calls-calls0, statuses-statuses0
	switch {
	case statuses > pulls:
		duplicated += statuses - pulls
		s.Failures = append(s.Failures, fmt.Sprintf("%d pull request guards set %d commit statuses", pulls, statuses))
	case statuses < pulls:
		fail("%d pull request guards set only %d commit statuses", pulls, statuses)
	}
	sent := rounds * webhookDeliveries
	s.Requests = rounds * (2*webhookDeliveries + badSignatures)
	s.ErrorRate = float64(s.Errors) / float64(s.Requests)
	s.Throughput = float64(s.Requests) / s.DurationSeconds
	s.Latency = percentiles(latencies)
	s.Metrics = map[string]float64{
		"latency_p50_ms":            s.Latency.P50,
		"latency_p95_ms":            s.Latency.P95,
		"latency_p99_ms":            s.Latency.P99,
		"error_rate":                s.ErrorRate,
		"duplicates_processed":      float64(duplicated),
		"bad_signature_accepted":    float64(badAccepted),
		"github_calls":              float64(calls),
		"github_calls_per_delivery": float64(calls) / float64(sent),
	}
	return s, nil
}
