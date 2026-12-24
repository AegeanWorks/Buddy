package think

import (
	"bytes"
	"context"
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
	"unicode"
	"unicode/utf8"

	"buddy/internal/config"
	"buddy/internal/core"
)

const maxClientStat = int64(1_000_000_000)

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
	MaxTokens   int           `json:"max_tokens"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
}

type Client struct {
	endpoint    *url.URL
	model       string
	apiKey      string
	allowRemote bool
	actionLoop  bool
	httpClient  *http.Client
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validAPIKey(apiKey string) bool {
	if !utf8.ValidString(apiKey) {
		return false
	}
	for _, r := range apiKey {
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func validateEndpointURL(rawURL string, allowRemote bool) (*url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errors.New("BUDDY_LLM_URL is not a valid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("BUDDY_LLM_URL scheme must be http or https, got %q", u.Scheme)
	}
	if u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return nil, errors.New("BUDDY_LLM_URL must be an absolute host URL without userinfo")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("BUDDY_LLM_URL must not contain a query or fragment")
	}
	loopback := isLoopbackHost(u.Hostname())
	if !loopback {
		if !allowRemote {
			return nil, fmt.Errorf("BUDDY_LLM_URL host %q is not loopback; set llm_allow_remote=true in the organism config to allow a remote endpoint", u.Hostname())
		}
		if u.Scheme != "https" {
			return nil, fmt.Errorf("remote BUDDY_LLM_URL host %q must use https", u.Hostname())
		}
	}
	return u, nil
}

func NewClient(cfg config.Config, getenv func(string) string) (*Client, error) {
	return newClientWithHTTPClient(cfg, getenv, nil)
}

func newClientWithHTTPClient(cfg config.Config, getenv func(string) string, hc *http.Client) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	rawURL := strings.TrimSpace(getenv("BUDDY_LLM_URL"))
	model := strings.TrimSpace(getenv("BUDDY_LLM_MODEL"))
	apiKey := getenv("BUDDY_LLM_API_KEY")
	if rawURL == "" {
		return nil, errors.New("BUDDY_LLM_URL is required when llm_enabled=true")
	}
	if model == "" {
		return nil, errors.New("BUDDY_LLM_MODEL is required when llm_enabled=true")
	}
	if !core.ValidLLMModel(model) {
		return nil, fmt.Errorf("BUDDY_LLM_MODEL must be control-free and at most %d runes", core.MaxLLMModelRunes)
	}
	if !validAPIKey(apiKey) {
		return nil, errors.New("BUDDY_LLM_API_KEY must be valid UTF-8 and control-free")
	}
	u, err := validateEndpointURL(rawURL, cfg.LLMAllowRemote)
	if err != nil {
		return nil, err
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/chat/completions"
	u.RawPath = ""
	c := &Client{
		endpoint:    u,
		model:       model,
		apiKey:      apiKey,
		allowRemote: cfg.LLMAllowRemote,
		actionLoop:  cfg.LLMActionLoop,
	}
	if hc != nil {
		c.httpClient = hc
		return c, nil
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           c.dialContext,
		DisableCompression:    true,
		TLSHandshakeTimeout:   10 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          2,
		ForceAttemptHTTP2:     true,
		ExpectContinueTimeout: 0,
	}
	c.httpClient = &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return c, nil
}

func (c *Client) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	if c.allowRemote {
		return dialer.DialContext(ctx, network, addr)
	}
	var loopbacks []net.IP
	if strings.EqualFold(host, "localhost") {
		entries, lerr := net.DefaultResolver.LookupIPAddr(ctx, host)
		if lerr != nil {
			return nil, lerr
		}
		for _, entry := range entries {
			if entry.IP.IsLoopback() {
				loopbacks = append(loopbacks, entry.IP)
			}
		}
		if len(loopbacks) == 0 {
			return nil, fmt.Errorf("LLM host %q did not resolve to a loopback address", host)
		}
	} else {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("LLM dial refused non-loopback host %q", host)
		}
		loopbacks = []net.IP{ip}
	}
	var lastErr error
	for _, ip := range loopbacks {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, fmt.Errorf("LLM dial to loopback failed: %w", lastErr)
}

func clampClientStat(v int64) int64 {
	if v < 0 {
		return 0
	}
	if v > maxClientStat {
		return maxClientStat
	}
	return v
}

func durationResult(start time.Time) int64 {
	d := time.Since(start).Milliseconds()
	return clampClientStat(d)
}

func (c *Client) Think(ctx context.Context, prompt []byte) Result {
	start := time.Now()
	systemPrompt := SystemPrompt
	if c.actionLoop {
		systemPrompt = SystemPromptActionLoop
	}
	res := Result{
		Model:        c.model,
		PromptSHA256: PromptDigestFor(systemPrompt, prompt),
	}
	fail := func(failure string) Result {
		res.OK = false
		res.Failure = failure
		res.DurationMs = durationResult(start)
		return res
	}
	if len(prompt) > MaxPromptBytes {
		return fail(core.LLMFailureConfig)
	}
	body, err := json.Marshal(chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: string(prompt)},
		},
		Temperature: 0,
		MaxTokens:   MaxOutputTokens,
	})
	if err != nil {
		return fail(core.LLMFailureConfig)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return fail(core.LLMFailureConfig)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fail(core.LLMFailureTimeout)
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return fail(core.LLMFailureCanceled)
		}
		return fail(core.LLMFailureHTTP)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail(core.LLMFailureHTTP)
	}
	data, rerr := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if rerr != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fail(core.LLMFailureTimeout)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return fail(core.LLMFailureCanceled)
		}
		return fail(core.LLMFailureHTTP)
	}
	if len(data) > MaxResponseBytes {
		return fail(core.LLMFailureSchema)
	}
	var wire chatResponse
	if err := json.Unmarshal(data, &wire); err != nil {
		return fail(core.LLMFailureSchema)
	}
	if len(wire.Choices) == 0 || wire.Choices[0].Message.Content == "" {
		return fail(core.LLMFailureSchema)
	}
	res.InputTokens = clampClientStat(wire.Usage.PromptTokens)
	res.OutputTokens = clampClientStat(wire.Usage.CompletionTokens)
	parsed, perr := ParseResponseFull(wire.Choices[0].Message.Content, c.actionLoop)
	if perr != nil {
		return fail(core.LLMFailureSchema)
	}
	res.OK = true
	res.Recommendation = parsed.Recommendation
	res.Confidence = parsed.Confidence
	res.Reason = parsed.Reason
	res.Plan = parsed.Plan
	res.GoalID = parsed.GoalID
	res.Failure = ""
	res.DurationMs = durationResult(start)
	return res
}
