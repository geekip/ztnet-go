// Package zerotier implements the local ZeroTier controller HTTP API. It never
// exposes the controller authentication token to callers or follows redirects.
package zerotier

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
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Object = map[string]any

const maxResponseBytes = 4 << 20

var (
	networkIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)
	nodeIDPattern    = regexp.MustCompile(`^[0-9a-f]{10}$`)
)

type UpstreamError struct {
	StatusCode int
	Message    string
}

func (e *UpstreamError) Error() string { return e.Message }

type Client struct {
	baseURL     string
	tokenFile   string
	tokenSource func() (string, error)
	http        *http.Client
}

func New(baseURL, tokenFile string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("controller URL must be an absolute http(s) URL without credentials, query, or fragment")
	}
	if strings.TrimSpace(tokenFile) == "" {
		return nil, errors.New("controller token file is required")
	}
	if timeout <= 0 {
		return nil, errors.New("controller timeout must be positive")
	}
	transport := &http.Transport{
		// The local controller must not accidentally travel through an HTTP proxy
		// inherited from the service environment.
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &Client{
		baseURL:   strings.TrimRight(u.String(), "/"),
		tokenFile: tokenFile,
		http: &http.Client{
			Timeout:   timeout,
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (c *Client) request(ctx context.Context, method, path string, body any, result any) error {
	// Re-read on each request so a token rotated by the daemon needs no panel restart.
	token, err := c.authenticationToken()
	if err != nil {
		return err
	}
	if len(token) > 4096 || token == "" || strings.ContainsAny(token, "\r\n") {
		return errors.New("controller authentication token file is empty or invalid")
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode controller request: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return errors.New("invalid controller request")
	}
	req.Header.Set("X-ZT1-Auth", token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("controller request canceled: %w", ctx.Err())
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return fmt.Errorf("controller request timed out: %w", context.DeadlineExceeded)
		}
		return errors.New("cannot connect to the ZeroTier controller")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		// Do not pass the upstream response body or Location through: a proxy or
		// faulty controller could echo authentication headers or other secrets.
		io.Copy(io.Discard, io.LimitReader(response.Body, 8192))
		message := fmt.Sprintf("ZeroTier controller returned HTTP %d", response.StatusCode)
		if text := http.StatusText(response.StatusCode); text != "" {
			message += " (" + text + ")"
		}
		return &UpstreamError{StatusCode: response.StatusCode, Message: message}
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return errors.New("cannot read controller response")
	}
	if len(data) > maxResponseBytes {
		return errors.New("controller response exceeds size limit")
	}
	if result == nil {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(result); err != nil {
		return errors.New("controller returned invalid JSON")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("controller returned invalid JSON")
	}
	return nil
}

// NewWithToken supports an encrypted application setting without writing its
// decrypted value to a second token file. The callback is invoked per request.
func NewWithToken(baseURL string, source func() (string, error), timeout time.Duration) (*Client, error) {
	if source == nil {
		return nil, errors.New("controller token source is required")
	}
	c, err := New(baseURL, "provided-by-token-source", timeout)
	if err != nil {
		return nil, err
	}
	c.tokenSource = source
	return c, nil
}

func (c *Client) authenticationToken() (string, error) {
	if c.tokenSource != nil {
		token, err := c.tokenSource()
		if err != nil {
			return "", errors.New("cannot read controller authentication token")
		}
		return strings.TrimSpace(token), nil
	}
	f, err := os.Open(c.tokenFile)
	if err != nil {
		return "", errors.New("cannot read controller authentication token file")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return "", errors.New("cannot read controller authentication token file")
	}
	if len(raw) > 4096 {
		return "", errors.New("controller authentication token file is too large")
	}
	return strings.TrimSpace(string(raw)), nil
}

func validateNetworkID(id string) error {
	if !networkIDPattern.MatchString(id) {
		return errors.New("network ID must contain 16 lowercase hexadecimal characters")
	}
	return nil
}

func validateNodeID(id string) error {
	if !nodeIDPattern.MatchString(id) {
		return errors.New("node ID must contain 10 lowercase hexadecimal characters")
	}
	return nil
}

func (c *Client) object(ctx context.Context, method, path string, body any) (Object, error) {
	var result Object
	if err := c.request(ctx, method, path, body, &result); err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.New("controller returned an empty object")
	}
	return result, nil
}

func (c *Client) Status(ctx context.Context) (Object, error) {
	return c.object(ctx, http.MethodGet, "/status", nil)
}

func (c *Client) Networks(ctx context.Context) ([]Object, error) {
	var ids []string
	if err := c.request(ctx, http.MethodGet, "/controller/network", nil, &ids); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if err := validateNetworkID(id); err != nil {
			return nil, errors.New("controller returned an invalid network ID")
		}
	}
	sort.Strings(ids)
	return fetchObjects(ctx, ids, c.Network)
}

func (c *Client) CreateNetwork(ctx context.Context, patch Object) (Object, error) {
	status, err := c.Status(ctx)
	if err != nil {
		return nil, err
	}
	address, ok := status["address"].(string)
	if !ok || validateNodeID(address) != nil {
		return nil, errors.New("controller status does not contain a valid node address")
	}
	body := make(Object, len(patch)+1)
	for key, value := range patch {
		body[key] = value
	}
	if _, exists := body["private"]; !exists {
		body["private"] = true
	}
	result, err := c.object(ctx, http.MethodPost, "/controller/network/"+address+"______", body)
	if err != nil {
		return nil, err
	}
	id, ok := result["id"].(string)
	if !ok || validateNetworkID(id) != nil {
		return nil, errors.New("controller did not return a valid created network ID")
	}
	return result, nil
}

func (c *Client) Network(ctx context.Context, nwid string) (Object, error) {
	if err := validateNetworkID(nwid); err != nil {
		return nil, err
	}
	result, err := c.object(ctx, http.MethodGet, "/controller/network/"+nwid, nil)
	if err == nil {
		result["id"] = nwid
	}
	return result, err
}

func (c *Client) UpdateNetwork(ctx context.Context, nwid string, patch Object) (Object, error) {
	if err := validateNetworkID(nwid); err != nil {
		return nil, err
	}
	result, err := c.object(ctx, http.MethodPost, "/controller/network/"+nwid, patch)
	if err == nil {
		result["id"] = nwid
	}
	return result, err
}

func (c *Client) DeleteNetwork(ctx context.Context, nwid string) error {
	if err := validateNetworkID(nwid); err != nil {
		return err
	}
	return c.request(ctx, http.MethodDelete, "/controller/network/"+nwid, nil, nil)
}

func (c *Client) Members(ctx context.Context, nwid string) ([]Object, error) {
	if err := validateNetworkID(nwid); err != nil {
		return nil, err
	}
	var revisions map[string]json.RawMessage
	if err := c.request(ctx, http.MethodGet, "/controller/network/"+nwid+"/member", nil, &revisions); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(revisions))
	for id := range revisions {
		if err := validateNodeID(id); err != nil {
			return nil, errors.New("controller returned an invalid member ID")
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return fetchObjects(ctx, ids, func(ctx context.Context, nodeid string) (Object, error) {
		return c.Member(ctx, nwid, nodeid)
	})
}

func (c *Client) Member(ctx context.Context, nwid, nodeid string) (Object, error) {
	if err := validateNetworkID(nwid); err != nil {
		return nil, err
	}
	if err := validateNodeID(nodeid); err != nil {
		return nil, err
	}
	result, err := c.object(ctx, http.MethodGet, "/controller/network/"+nwid+"/member/"+nodeid, nil)
	if err == nil {
		result["id"] = nodeid
		result["nwid"] = nwid
		if result["ipAssignments"] == nil {
			result["ipAssignments"] = []string{}
		}
	}
	return result, err
}

func (c *Client) UpdateMember(ctx context.Context, nwid, nodeid string, patch Object) (Object, error) {
	if err := validateNetworkID(nwid); err != nil {
		return nil, err
	}
	if err := validateNodeID(nodeid); err != nil {
		return nil, err
	}
	result, err := c.object(ctx, http.MethodPost, "/controller/network/"+nwid+"/member/"+nodeid, patch)
	if err == nil {
		result["id"] = nodeid
		result["nwid"] = nwid
	}
	return result, err
}

func (c *Client) DeleteMember(ctx context.Context, nwid, nodeid string) error {
	if err := validateNetworkID(nwid); err != nil {
		return err
	}
	if err := validateNodeID(nodeid); err != nil {
		return err
	}
	return c.request(ctx, http.MethodDelete, "/controller/network/"+nwid+"/member/"+nodeid, nil, nil)
}

// fetchObjects bounds both goroutine count and concurrent controller requests.
// Any failed lookup fails the list instead of silently presenting a partial set.
func fetchObjects(ctx context.Context, ids []string, fetch func(context.Context, string) (Object, error)) ([]Object, error) {
	result := make([]Object, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	workers := min(4, len(ids))
	jobs := make(chan int)
	var firstErr error
	var errOnce sync.Once
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for index := range jobs {
				if ctx.Err() != nil {
					continue
				}
				object, err := fetch(ctx, ids[index])
				if err != nil {
					errOnce.Do(func() { firstErr = err; cancel() })
					continue
				}
				result[index] = object
			}
		})
	}
send:
	for i := range ids {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break send
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
