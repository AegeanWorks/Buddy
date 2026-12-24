package worldadapter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
)

const (
	httpPlannedPrefix = "remote:http/"
	httpMaxTasks      = 64
	httpMaxResults    = 64
	httpMaxBody       = 64 * 1024
	httpUserAgent     = "buddy-world-http/1"
)

type httpAdapter struct {
	cfg    config.Config
	getenv func(string) string
}

type httpTasksWire struct {
	Schema int         `json:"schema"`
	Tasks  *[]taskWire `json:"tasks"`
}

type httpResultsWire struct {
	Schema  int           `json:"schema"`
	Results *[]resultWire `json:"results"`
}

type httpAckWire struct {
	Schema    int    `json:"schema"`
	RequestID string `json:"request_id"`
}

func init() {
	Register(config.WorldAdapterHTTP, func(world string, cfg config.Config) (Adapter, error) {
		return &httpAdapter{cfg: cfg, getenv: os.Getenv}, nil
	})
}

var (
	_ Adapter            = (*httpAdapter)(nil)
	_ RemoteAdapter      = (*httpAdapter)(nil)
	_ ArtifactReconciler = (*httpAdapter)(nil)
)

func (a *httpAdapter) Name() string          { return config.WorldAdapterHTTP }
func (a *httpAdapter) EnsureLayout() error   { return nil }
func (a *httpAdapter) StateDirs() [][]string { return nil }
func (a *httpAdapter) EffectType() string    { return core.WorldEffectRequest }
func (a *httpAdapter) PlannedPath(id string) string {
	return httpPlannedPrefix + id
}

// ArtifactCheck classifies remote synthetic plan paths: a remote request is
// never verifiable from a local artifact, so planned-only effects stay orphaned
// and started/leased effects surface as OutcomeUnknown (never guessed/retried).
func (a *httpAdapter) ArtifactCheck(path, contentHash string) (matched, denied, handled bool) {
	if strings.HasPrefix(path, httpPlannedPrefix) {
		return false, false, true
	}
	return false, false, false
}

func (a *httpAdapter) ValidateRequest(req core.EffectRequested) error {
	if req.Type != core.WorldEffectRequest {
		return fmt.Errorf("effect type %q is not an http request", req.Type)
	}
	if req.Delivery != core.DeliveryAsync {
		return fmt.Errorf("delivery class %d not permitted for %s (async only)", req.Delivery, core.WorldEffectRequest)
	}
	if req.To != "" {
		return fmt.Errorf("%s must not carry a message target", core.WorldEffectRequest)
	}
	if !core.ValidEffectID(req.ID) {
		return fmt.Errorf("invalid effect id %q", req.ID)
	}
	if !core.ValidTaskHash(req.TaskHash) {
		return fmt.Errorf("invalid task hash %q", req.TaskHash)
	}
	return nil
}

func (a *httpAdapter) RenderRequest(req core.EffectRequested, from, ts string) (string, error) {
	if err := a.ValidateRequest(req); err != nil {
		return "", err
	}
	return renderRequestBody("http-request", req, from, ts)
}

// settings resolves the endpoint and optional bearer token from the environment
// at call time (never from config/logs). Invalid configuration fails closed.
func (a *httpAdapter) settings() (base *url.URL, token string, err error) {
	getenv := a.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	raw := strings.TrimSpace(getenv("BUDDY_WORLD_HTTP_URL"))
	if raw == "" {
		return nil, "", errors.New("BUDDY_WORLD_HTTP_URL is required for the http world adapter")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, "", errors.New("BUDDY_WORLD_HTTP_URL must be a clean http(s) base URL")
	}
	host := u.Hostname()
	loopback := isLoopbackHost(host)
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && loopback:
	case u.Scheme == "http" && !loopback:
		if !a.cfg.WorldAllowRemote {
			return nil, "", errors.New("non-loopback BUDDY_WORLD_HTTP_URL requires world_allow_remote and https")
		}
		return nil, "", errors.New("non-loopback BUDDY_WORLD_HTTP_URL must use https")
	default:
		return nil, "", errors.New("BUDDY_WORLD_HTTP_URL must use http (loopback) or https")
	}
	if !loopback && !a.cfg.WorldAllowRemote {
		return nil, "", errors.New("non-loopback BUDDY_WORLD_HTTP_URL requires world_allow_remote")
	}
	u.RawPath = ""
	u.Path = strings.TrimRight(u.Path, "/")
	// Trim surrounding whitespace (common in .env files); interior control
	// characters are still rejected because they would corrupt the header.
	token = strings.TrimSpace(getenv("BUDDY_WORLD_HTTP_TOKEN"))
	for _, r := range token {
		if r < 0x20 || r == 0x7f {
			return nil, "", errors.New("BUDDY_WORLD_HTTP_TOKEN must be control-free")
		}
	}
	return u, token, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (a *httpAdapter) timeout() time.Duration {
	ms := a.cfg.WorldTimeoutMs
	if ms <= 0 {
		ms = config.DefaultWorldTimeoutMs
	}
	return time.Duration(ms) * time.Millisecond
}

// client builds an HTTP client that never follows redirects and, unless
// remote endpoints are explicitly allowed, only dials loopback addresses.
func (a *httpAdapter) client() *http.Client {
	timeout := a.timeout()
	allowRemote := a.cfg.WorldAllowRemote
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil {
				if ip := net.ParseIP(host); ip != nil {
					ips = []net.IP{ip}
				} else {
					return nil, err
				}
			}
			d := &net.Dialer{Timeout: timeout}
			for _, ip := range ips {
				if !allowRemote && !ip.IsLoopback() {
					continue
				}
				return d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			return nil, errors.New("no permitted address")
		},
		DisableCompression:  true,
		TLSHandshakeTimeout: timeout,
		MaxIdleConns:        2,
		IdleConnTimeout:     30 * time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (a *httpAdapter) request(ctx context.Context, method, rawURL, token string, body []byte, idempotencyKey string) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", httpUserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return a.client().Do(req)
}

func readLimited(r io.Reader) ([]byte, bool, error) {
	b, err := io.ReadAll(io.LimitReader(r, httpMaxBody+1))
	if err != nil {
		return nil, false, err
	}
	if len(b) > httpMaxBody {
		return nil, true, nil
	}
	return b, false, nil
}

// getJSON performs one GET with its own per-call timeout (each poll gets the
// full configured budget; a slow /tasks poll cannot starve /results).
func (a *httpAdapter) getJSON(target, token string) (status int, body []byte, oversize bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), a.timeout())
	defer cancel()
	resp, err := a.request(ctx, http.MethodGet, target, token, nil, "")
	if err != nil {
		return 0, nil, false, err
	}
	defer resp.Body.Close()
	body, oversize, rerr := readLimited(resp.Body)
	if rerr != nil {
		return resp.StatusCode, nil, false, rerr
	}
	return resp.StatusCode, body, oversize, nil
}

// Sense polls GET /tasks and GET /results once per call (tick cadence is the
// pacing limiter) and returns validated Perceived/WorldResult events. Any
// config, transport, status, schema or cap failure fails closed with one Halted
// event (no partial events from a failed poll).
func (a *httpAdapter) Sense() []core.Event {
	base, token, err := a.settings()
	if err != nil {
		return []core.Event{core.Halted{Reason: core.HaltVeto}}
	}
	status, body, oversize, err := a.getJSON(base.String()+"/tasks", token)
	if err != nil {
		return []core.Event{core.Halted{Reason: core.HaltPerceive}}
	}
	if oversize {
		return []core.Event{core.Halted{Reason: core.HaltCaps}}
	}
	var tasks []core.Event
	switch status {
	case http.StatusNoContent:
	case http.StatusOK:
		var wire httpTasksWire
		if derr := decodeStrict(body, &wire); derr != nil || wire.Schema != SchemaVersion || wire.Tasks == nil || len(*wire.Tasks) > httpMaxTasks {
			return []core.Event{core.Halted{Reason: core.HaltCaps}}
		}
		for _, tw := range *wire.Tasks {
			task, terr := parseTaskWire(tw)
			if terr != nil {
				return []core.Event{core.Halted{Reason: core.HaltCaps}}
			}
			canonical, merr := json.Marshal(taskWire{Schema: SchemaVersion, ID: task.ID, Ref: task.Ref})
			if merr != nil {
				return []core.Event{core.Halted{Reason: core.HaltCaps}}
			}
			sum := sha256.Sum256(canonical)
			tasks = append(tasks, core.Perceived{
				Source:  core.WorldSourceHTTP,
				Hash:    hex.EncodeToString(sum[:]),
				Size:    int64(len(canonical)),
				IsNovel: true,
			})
		}
	default:
		return []core.Event{core.Halted{Reason: core.HaltPerceive}}
	}

	status, body, oversize, err = a.getJSON(base.String()+"/results", token)
	if err != nil {
		return []core.Event{core.Halted{Reason: core.HaltPerceive}}
	}
	if oversize {
		return []core.Event{core.Halted{Reason: core.HaltCaps}}
	}
	var results []core.Event
	switch status {
	case http.StatusNoContent:
	case http.StatusOK:
		var wire httpResultsWire
		if derr := decodeStrict(body, &wire); derr != nil || wire.Schema != SchemaVersion || wire.Results == nil || len(*wire.Results) > httpMaxResults {
			return []core.Event{core.Halted{Reason: core.HaltCaps}}
		}
		for _, rw := range *wire.Results {
			res, rerr := parseResultWire(rw)
			if rerr != nil {
				return []core.Event{core.Halted{Reason: core.HaltCaps}}
			}
			results = append(results, res)
		}
	default:
		return []core.Event{core.Halted{Reason: core.HaltPerceive}}
	}
	out := make([]core.Event, 0, len(tasks)+len(results))
	out = append(out, tasks...)
	out = append(out, results...)
	return out
}

// ExecuteEffect POSTs the rendered closed request to /requests/<id> with an
// Idempotency-Key. Every failure maps to a bounded programmatic reason token
// (never a URL, token, or body); success requires a 2xx status and, for 200, a
// strict ack JSON matching the request id.
func (a *httpAdapter) ExecuteEffect(ctx context.Context, req core.EffectRequested, plan core.EffectPlanned, body string) ExecResult {
	fail := func(denied bool, reason string) ExecResult {
		return ExecResult{OK: false, Denied: denied, Path: plan.Path, Reason: reason}
	}
	if err := a.ValidateRequest(req); err != nil {
		return fail(true, "http-config")
	}
	if ctx.Err() != nil {
		return ExecResult{OK: false, Canceled: true, Path: plan.Path, Reason: "canceled"}
	}
	base, token, err := a.settings()
	if err != nil {
		return fail(true, "http-config")
	}
	resp, err := a.request(ctx, http.MethodPost, base.String()+"/requests/"+req.ID, token, []byte(body), req.ID)
	if err != nil {
		if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ExecResult{OK: false, Canceled: true, Path: plan.Path, Reason: "canceled"}
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return fail(false, "http-timeout")
		}
		return fail(false, "http-error")
	}
	defer resp.Body.Close()
	raw, oversize, rerr := readLimited(resp.Body)
	if rerr != nil {
		return fail(false, "http-error")
	}
	if oversize {
		return fail(false, "http-schema")
	}
	switch resp.StatusCode {
	case http.StatusNoContent:
		return ExecResult{OK: true, Path: plan.Path, Hash: plan.ContentHash}
	case http.StatusOK, http.StatusCreated, http.StatusAccepted:
		var ack httpAckWire
		if derr := decodeStrict(raw, &ack); derr != nil || ack.Schema != SchemaVersion || ack.RequestID != req.ID {
			return fail(false, "http-schema")
		}
		return ExecResult{OK: true, Path: plan.Path, Hash: plan.ContentHash}
	default:
		return fail(false, fmt.Sprintf("http-status-%d", resp.StatusCode))
	}
}
