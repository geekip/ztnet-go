// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	webhookQueueCapacity = 64
	webhookWorkerLimit   = 2
	webhookWorkerIdle    = 30 * time.Second
	webhookTimeout       = 10 * time.Second
	webhookMaxPayload    = 1 << 20
)

type webhookJob struct {
	id             string
	organizationID string
	event          string
	payload        []byte
}

type webhookLookup func(context.Context, string, string) ([]netip.Addr, error)
type webhookDial func(context.Context, string, string) (net.Conn, error)
type webhookSender func(context.Context, string, string, []byte) (int, error)

type webhookTarget struct {
	url       *url.URL
	addresses []netip.Addr
}

// centralPublicIP already excludes private and most reserved networks. These
// additional ranges include transition mechanisms and the Alibaba metadata IP,
// which must remain forbidden even when the operator enables private targets.
var webhookReservedRanges = func() []netip.Prefix {
	ranges := []string{"0.0.0.0/8", "100.100.100.200/32", "192.88.99.0/24", "::/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/32", "2002::/16"}
	out := make([]netip.Prefix, 0, len(ranges))
	for _, raw := range ranges {
		out = append(out, netip.MustParsePrefix(raw))
	}
	return out
}()

func webhookAllowsPrivate() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("WEBHOOK_ALLOW_PRIVATE_TARGETS")), "true")
}

func webhookAllowedIP(ip netip.Addr, allowPrivate bool) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, prefix := range webhookReservedRanges {
		if prefix.Contains(ip) {
			return false
		}
	}
	if centralPublicIP(ip) {
		return true
	}
	return allowPrivate && (ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip))
}

func resolveWebhookTarget(ctx context.Context, raw string, lookup webhookLookup) (webhookTarget, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" || len(raw) > 2048 {
		return webhookTarget{}, errors.New("Webhook must be an HTTPS URL without credentials or fragment")
	}
	if port := u.Port(); port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return webhookTarget{}, errors.New("Webhook URL has an invalid port")
		}
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || host == "localhost.localdomain" || host == "ip6-localhost" || strings.HasSuffix(host, ".localhost") {
		return webhookTarget{}, errors.New("Webhook cannot target a loopback hostname")
	}
	var addresses []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addresses = []netip.Addr{ip}
	} else {
		lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		addresses, err = lookup(lookupCtx, "ip", host)
		if err != nil || len(addresses) == 0 {
			return webhookTarget{}, errors.New("Cannot resolve webhook host")
		}
	}
	allowPrivate := webhookAllowsPrivate()
	for _, address := range addresses {
		if !webhookAllowedIP(address, allowPrivate) {
			return webhookTarget{}, errors.New("Webhook address is private or reserved; WEBHOOK_ALLOW_PRIVATE_TARGETS=true permits only private networks, never loopback or metadata")
		}
	}
	return webhookTarget{url: u, addresses: addresses}, nil
}

// validateWebhookTarget is shared by the organization form's save validation.
// Delivery performs the same check again and pins the checked DNS answers.
func validateWebhookTarget(ctx context.Context, raw string) error {
	_, err := resolveWebhookTarget(ctx, raw, net.DefaultResolver.LookupNetIP)
	if err != nil {
		return Fail(400, "BAD_REQUEST", err.Error())
	}
	return nil
}

func webhookTransport(target webhookTarget, dial webhookDial) *http.Transport {
	port := target.url.Port()
	if port == "" {
		port = "443"
	}
	return &http.Transport{
		Proxy:                 nil,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, ServerName: target.url.Hostname()},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: webhookTimeout,
		DisableKeepAlives:     true,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var last error
			for _, address := range target.addresses {
				conn, err := dial(ctx, network, net.JoinHostPort(address.Unmap().String(), port))
				if err == nil {
					return conn, nil
				}
				last = err
			}
			if last == nil {
				last = errors.New("Webhook host has no allowed address")
			}
			return nil, last
		},
	}
}

func webhookRequest(ctx context.Context, raw, secret string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ZTNET-Go-Webhook/1")
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write(body)
		req.Header.Set("X-ZTNET-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	return req, nil
}

func webhookResponse(client *http.Client, req *http.Request) (int, error) {
	resp, err := client.Do(req)
	if err != nil {
		// Do not persist a URL (which may contain a secret query) or transport
		// details in the organization-visible delivery status.
		return 0, errors.New("Webhook HTTPS request failed or timed out")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("Webhook returned HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

func webhookHTTPClient(transport http.RoundTripper) *http.Client {
	return &http.Client{Transport: transport, Timeout: webhookTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func sendWebhookHTTP(ctx context.Context, raw, secret string, body []byte) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, webhookTimeout)
	defer cancel()
	target, err := resolveWebhookTarget(ctx, raw, net.DefaultResolver.LookupNetIP)
	if err != nil {
		return 0, err
	}
	transport := webhookTransport(target, (&net.Dialer{Timeout: 5 * time.Second}).DialContext)
	defer transport.CloseIdleConnections()
	client := webhookHTTPClient(transport)
	req, err := webhookRequest(ctx, target.url.String(), secret, body)
	if err != nil {
		return 0, errors.New("Cannot construct webhook request")
	}
	return webhookResponse(client, req)
}

func webhookSubscribed(doc Object, organizationID, event string) bool {
	if !Bool(doc["enabled"]) || Str(doc["organizationId"]) != organizationID {
		return false
	}
	for _, subscribed := range Strings(doc["eventTypes"]) {
		if subscribed == event {
			return true
		}
	}
	return false
}

func (a *App) deliverWebhooks(ctx context.Context, _ string, data Object) {
	organizationID, event := Str(data["organizationId"]), Str(data["hookType"])
	if organizationID == "" || event == "" {
		return
	}
	docs, err := a.Docs(ctx, "webhook")
	if err != nil {
		slog.Error("Cannot load organization webhooks", "organization", organizationID)
		return
	}
	body, err := json.Marshal(data)
	if err != nil || len(body) > webhookMaxPayload {
		slog.Error("Webhook payload is invalid or exceeds size limit", "organization", organizationID, "event", event)
		return
	}
	for _, doc := range docs {
		if !webhookSubscribed(doc, organizationID, event) {
			continue
		}
		job := webhookJob{id: Str(doc["id"]), organizationID: organizationID, event: event, payload: body}
		if !a.enqueueWebhook(job) {
			slog.Warn("Webhook queue is full; event was not queued", "webhook", job.id, "event", event)
		}
	}
}

// At most two jobs execute concurrently and 64 wait in memory. Workers exit
// when idle. Neither queue saturation nor a slow receiver blocks a mutation.
func (a *App) enqueueWebhook(job webhookJob) bool {
	a.webhookMu.Lock()
	defer a.webhookMu.Unlock()
	if a.webhookQueue == nil {
		a.webhookQueue = make(chan webhookJob, webhookQueueCapacity)
	}
	select {
	case a.webhookQueue <- job:
	default:
		return false
	}
	if a.webhookWorkers < webhookWorkerLimit {
		a.webhookWorkers++
		go a.webhookLoop(a.webhookQueue)
	}
	return true
}

func (a *App) webhookLoop(queue <-chan webhookJob) {
	for {
		timer := time.NewTimer(webhookWorkerIdle)
		select {
		case job := <-queue:
			timer.Stop()
			a.processWebhookJob(job, sendWebhookHTTP)
		case <-timer.C:
			a.webhookMu.Lock()
			if len(queue) == 0 {
				a.webhookWorkers--
				a.webhookMu.Unlock()
				return
			}
			a.webhookMu.Unlock()
		}
	}
}

func (a *App) processWebhookJob(job webhookJob, send webhookSender) {
	ctx, cancel := context.WithTimeout(context.Background(), webhookTimeout)
	defer cancel()
	doc, err := a.Doc(ctx, "webhook", job.id)
	if err != nil || !webhookSubscribed(doc, job.organizationID, job.event) {
		return
	}
	status, deliveryErr := send(ctx, Str(doc["url"]), Str(doc["secret"]), job.payload)
	result := Object{"lastDelivery": Now(), "lastDeliveryStatus": status, "lastDeliverySuccess": deliveryErr == nil, "lastDeliveryError": "", "lastDeliveryEvent": job.event}
	if deliveryErr != nil {
		result["lastDeliveryError"] = deliveryErr.Error()
	}
	// Network I/O happens outside WriteMu; serialize only the document update.
	// A webhook deleted or reconfigured during delivery is never resurrected.
	a.WriteMu.Lock()
	defer a.WriteMu.Unlock()
	saveCtx, saveCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer saveCancel()
	current, err := a.Doc(saveCtx, "webhook", job.id)
	if err != nil || len(current) == 0 || Str(current["organizationId"]) != job.organizationID || Str(current["url"]) != Str(doc["url"]) {
		return
	}
	if err := a.SaveDoc(saveCtx, "webhook", job.id, Merge(current, result)); err != nil {
		slog.Error("Cannot record webhook delivery", "webhook", job.id)
	}
}
