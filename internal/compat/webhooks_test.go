// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestWebhookAddressPolicyAndPrivateOptIn(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "169.254.169.254", "100.100.100.200", "fe80::1", "0.0.0.1", "192.0.2.1", "198.51.100.1", "203.0.113.1", "198.18.0.1", "192.88.99.1", "2001:db8::1", "64:ff9b::a00:1", "2002:a00:1::", "2001::1", "ff02::1", "224.0.0.1"} {
		for _, allowPrivate := range []bool{false, true} {
			if webhookAllowedIP(netip.MustParseAddr(raw), allowPrivate) {
				t.Errorf("reserved address %s accepted with private=%v", raw, allowPrivate)
			}
		}
	}
	for _, raw := range []string{"10.1.2.3", "172.18.0.2", "192.168.1.10", "100.64.1.2", "fd12:3456::1", "::ffff:10.1.2.3"} {
		if webhookAllowedIP(netip.MustParseAddr(raw), false) || !webhookAllowedIP(netip.MustParseAddr(raw), true) {
			t.Errorf("private opt-in mishandled for %s", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if !webhookAllowedIP(netip.MustParseAddr(raw), false) {
			t.Errorf("public address %s rejected", raw)
		}
	}
	if webhookAllowedIP(netip.Addr{}, true) || webhookAllowedIP(netip.MustParseAddr("fe80::1%eth0"), true) {
		t.Fatal("invalid or scoped address accepted")
	}
}

func TestWebhookURLAndDNSValidation(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "false")
	lookups := 0
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		lookups++
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	for _, raw := range []string{"http://1.1.1.1/hook", "https://user:pass@1.1.1.1/hook", "https://localhost/hook", "https://x.localhost./hook", "https://localhost.localdomain/hook", "https://1.1.1.1:0/hook", "https://1.1.1.1:99999/hook", "https://1.1.1.1/hook#fragment", "https:///hook"} {
		if _, err := resolveWebhookTarget(context.Background(), raw, lookup); err == nil {
			t.Errorf("invalid URL accepted: %s", raw)
		}
	}
	if lookups != 0 {
		t.Fatal("obviously invalid URLs triggered DNS")
	}
	target, err := resolveWebhookTarget(context.Background(), "https://hooks.example.test:8443/hook?key=preserved", lookup)
	if err != nil || target.url.Port() != "8443" || len(target.addresses) != 1 || lookups != 1 {
		t.Fatalf("public target: %#v %v lookups=%d", target, err, lookups)
	}
	for _, addresses := range [][]netip.Addr{
		{},
		{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("127.0.0.1")},
		{netip.MustParseAddr("10.0.0.1")},
	} {
		_, err := resolveWebhookTarget(context.Background(), "https://hooks.example.test/hook", func(context.Context, string, string) ([]netip.Addr, error) { return addresses, nil })
		if err == nil {
			t.Fatalf("unsafe DNS answers accepted: %v", addresses)
		}
	}
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", " TRUE ")
	if _, err := resolveWebhookTarget(context.Background(), "https://10.0.0.1/hook", lookup); err != nil {
		t.Fatal(err)
	}
	if err := validateWebhookTarget(context.Background(), "https://100.100.100.200/metadata"); err == nil {
		t.Fatal("Alibaba metadata allowed by private-network opt-in")
	}
}

func TestWebhookDialPinsValidatedAddressesAndKeepsTLSIdentity(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "false")
	queries := 0
	target, err := resolveWebhookTarget(context.Background(), "https://hooks.example.test:8443/hook", func(context.Context, string, string) ([]netip.Addr, error) {
		queries++
		if queries > 1 {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8")}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	attempts := []string{}
	transport := webhookTransport(target, func(_ context.Context, _ string, address string) (net.Conn, error) {
		attempts = append(attempts, address)
		return nil, errors.New("mock network unavailable")
	})
	_, _ = transport.DialContext(context.Background(), "tcp", "hooks.example.test:8443")
	if strings.Join(attempts, ",") != "1.1.1.1:8443,8.8.8.8:8443" || queries != 1 {
		t.Fatalf("DNS was not pinned: attempts=%v queries=%d", attempts, queries)
	}
	if transport.Proxy != nil || transport.TLSClientConfig.InsecureSkipVerify || transport.TLSClientConfig.ServerName != "hooks.example.test" || transport.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Fatal("TLS identity verification or proxy policy changed")
	}
}

type webhookRoundTrip func(*http.Request) (*http.Response, error)

func (f webhookRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWebhookSignedPayloadAndRedirectRefusal(t *testing.T) {
	body := []byte(`{"hookType":"NETWORK_CREATED","organizationId":"org-1","networkId":"abcdef0123456789"}`)
	req, err := webhookRequest(context.Background(), "https://hooks.example.test/hook?key=preserved", "test-secret", body)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := webhookHTTPClient(webhookRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		got, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, []byte("test-secret"))
		_, _ = mac.Write(got)
		if string(got) != string(body) || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-ZTNET-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) || r.URL.RawQuery != "key=preserved" {
			t.Fatal("payload, signature or request metadata changed")
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://127.0.0.1/private"}}, Body: io.NopCloser(strings.NewReader("redirect")), Request: r}, nil
	}))
	status, err := webhookResponse(client, req)
	if calls != 1 || status != 302 || err == nil {
		t.Fatalf("redirect followed or accepted: calls=%d status=%d error=%v", calls, status, err)
	}
	unsigned, err := webhookRequest(context.Background(), "https://hooks.example.test/hook", "", body)
	if err != nil || unsigned.Header.Get("X-ZTNET-Signature") != "" {
		t.Fatal("empty secret unexpectedly signed")
	}
	client = webhookHTTPClient(webhookRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 204, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	}))
	if status, err = webhookResponse(client, unsigned); status != 204 || err != nil {
		t.Fatalf("successful delivery rejected: %d %v", status, err)
	}
}

func TestWebhookSelectionQueueBoundAndPayloadSnapshot(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	// Reserve worker slots without launching workers so queued jobs can be
	// inspected deterministically and no network request can occur in this test.
	a.webhookWorkers = webhookWorkerLimit
	for _, doc := range []Object{
		{"id": "matched", "organizationId": "org-1", "enabled": true, "eventTypes": []string{"NETWORK_CREATED"}},
		{"id": "disabled", "organizationId": "org-1", "enabled": false, "eventTypes": []string{"NETWORK_CREATED"}},
		{"id": "other-org", "organizationId": "org-2", "enabled": true, "eventTypes": []string{"NETWORK_CREATED"}},
		{"id": "other-event", "organizationId": "org-1", "enabled": true, "eventTypes": []string{"NETWORK_JOIN"}},
	} {
		if err := a.SaveDoc(ctx, "webhook", Str(doc["id"]), doc); err != nil {
			t.Fatal(err)
		}
	}
	a.deliverWebhooks(ctx, "network-members", Object{"organizationId": "org-1"})
	a.deliverWebhooks(ctx, "NETWORK_CREATED", Object{"hookType": "NETWORK_CREATED"})
	if a.webhookQueue != nil {
		t.Fatal("non-webhook or personal event started the queue")
	}
	payload := Object{"organizationId": "org-1", "hookType": "NETWORK_CREATED", "changes": Object{"name": "before"}}
	a.deliverWebhooks(ctx, "network-members", payload)
	Obj(payload["changes"])["name"] = "after"
	if len(a.webhookQueue) != 1 {
		t.Fatalf("wrong webhook selected: %d", len(a.webhookQueue))
	}
	job := <-a.webhookQueue
	var snapshot Object
	if err := json.Unmarshal(job.payload, &snapshot); err != nil || job.id != "matched" || Obj(snapshot["changes"])["name"] != "before" {
		t.Fatalf("payload not snapshotted: %s %#v %v", job.id, snapshot, err)
	}
	for range webhookQueueCapacity {
		if !a.enqueueWebhook(job) {
			t.Fatal("queue rejected before capacity")
		}
	}
	start := time.Now()
	if a.enqueueWebhook(job) || len(a.webhookQueue) != webhookQueueCapacity || time.Since(start) > time.Second {
		t.Fatal("queue not bounded or saturation blocked")
	}
}

func TestWebhookDeliveryStatusAndConcurrentDeletion(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	doc := Object{"id": "hook-1", "organizationId": "org-1", "enabled": true, "eventTypes": []string{"NETWORK_CREATED"}, "url": "https://hooks.example.test/hook", "secret": "signing-secret"}
	job := webhookJob{id: "hook-1", organizationID: "org-1", event: "NETWORK_CREATED", payload: []byte(`{"hookType":"NETWORK_CREATED"}`)}
	if err := a.SaveDoc(ctx, "webhook", job.id, doc); err != nil {
		t.Fatal(err)
	}
	a.processWebhookJob(job, func(_ context.Context, raw, secret string, body []byte) (int, error) {
		if raw != Str(doc["url"]) || secret != "signing-secret" || string(body) != string(job.payload) {
			t.Fatal("delivery metadata changed")
		}
		if !a.WriteMu.TryLock() {
			t.Fatal("network request ran while holding mutation lock")
		}
		a.WriteMu.Unlock()
		return 204, nil
	})
	got, err := a.Doc(ctx, "webhook", job.id)
	if err != nil || !Bool(got["lastDeliverySuccess"]) || Num(got["lastDeliveryStatus"]) != 204 || Str(got["lastDeliveryEvent"]) != job.event || Str(got["lastDelivery"]) == "" {
		t.Fatalf("success status not persisted: %#v %v", got, err)
	}
	a.processWebhookJob(job, func(context.Context, string, string, []byte) (int, error) {
		return 503, errors.New("Webhook returned HTTP 503")
	})
	got, err = a.Doc(ctx, "webhook", job.id)
	if err != nil || Bool(got["lastDeliverySuccess"]) || Num(got["lastDeliveryStatus"]) != 503 || Str(got["lastDeliveryError"]) == "" {
		t.Fatalf("failure status not persisted: %#v %v", got, err)
	}
	a.processWebhookJob(job, func(context.Context, string, string, []byte) (int, error) {
		a.WriteMu.Lock()
		defer a.WriteMu.Unlock()
		if err := a.DeleteDoc(ctx, "webhook", job.id); err != nil {
			t.Fatal(err)
		}
		return 204, nil
	})
	got, err = a.Doc(ctx, "webhook", job.id)
	if err != nil || len(got) != 0 {
		t.Fatalf("deleted webhook resurrected: %#v %v", got, err)
	}
	a.processWebhookJob(job, func(context.Context, string, string, []byte) (int, error) {
		t.Fatal("deleted queued webhook was delivered")
		return 0, nil
	})
}
