package zerotier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testNetworkID = "abcdef1234000001"
const testNodeID = "1234567890"

func testClient(t *testing.T, handler http.HandlerFunc) (*Client, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	tokenFile := filepath.Join(t.TempDir(), "authtoken.secret")
	if err := os.WriteFile(tokenFile, []byte("first-test-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := New(server.URL, tokenFile, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.http.CloseIdleConnections)
	return c, tokenFile
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

func TestControllerNetworkAndMemberLifecycle(t *testing.T) {
	var created, updated, deleted atomic.Bool
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-ZT1-Auth") != "first-test-token" {
			t.Error("controller token was not sent")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /status":
			writeJSON(w, Object{"address": "abcdef1234", "version": "1.16.2"})
		case "GET /controller/network":
			writeJSON(w, []string{testNetworkID})
		case "GET /controller/network/" + testNetworkID:
			writeJSON(w, Object{"id": testNetworkID, "name": "test", "private": true})
		case "POST /controller/network/abcdef1234______":
			var body Object
			json.NewDecoder(r.Body).Decode(&body)
			if body["private"] != true || body["name"] != "new network" {
				t.Errorf("create request: %+v", body)
			}
			created.Store(true)
			writeJSON(w, Object{"id": testNetworkID, "name": body["name"]})
		case "GET /controller/network/" + testNetworkID + "/member":
			writeJSON(w, map[string]int{testNodeID: 4})
		case "GET /controller/network/" + testNetworkID + "/member/" + testNodeID:
			writeJSON(w, Object{"authorized": false})
		case "POST /controller/network/" + testNetworkID + "/member/" + testNodeID:
			var body Object
			json.NewDecoder(r.Body).Decode(&body)
			if body["authorized"] != true {
				t.Errorf("member update: %+v", body)
			}
			updated.Store(true)
			writeJSON(w, body)
		case "DELETE /controller/network/" + testNetworkID + "/member/" + testNodeID:
			deleted.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	})
	ctx := context.Background()
	networks, err := c.Networks(ctx)
	if err != nil || len(networks) != 1 || networks[0]["id"] != testNetworkID {
		t.Fatalf("network list: %+v %v", networks, err)
	}
	patch := Object{"name": "new network"}
	if _, err := c.CreateNetwork(ctx, patch); err != nil || !created.Load() {
		t.Fatalf("create network: %v", err)
	}
	if _, exists := patch["private"]; exists {
		t.Fatal("client mutated caller's create object")
	}
	members, err := c.Members(ctx, testNetworkID)
	if err != nil || len(members) != 1 || members[0]["id"] != testNodeID || members[0]["nwid"] != testNetworkID {
		t.Fatalf("member list: %+v %v", members, err)
	}
	if _, err := c.UpdateMember(ctx, testNetworkID, testNodeID, Object{"authorized": true}); err != nil || !updated.Load() {
		t.Fatalf("update member: %v", err)
	}
	if err := c.DeleteMember(ctx, testNetworkID, testNodeID); err != nil || !deleted.Load() {
		t.Fatalf("delete member: %v", err)
	}
}

func TestTokenRotationAndErrorSanitization(t *testing.T) {
	var token atomic.Value
	token.Store("first-test-token")
	c, file := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-ZT1-Auth") != token.Load().(string) {
			t.Error("did not reload the rotated token")
		}
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"echoed secret: `+token.Load().(string)+`"}`)
	})
	for _, next := range []string{"first-test-token", "rotated-test-token"} {
		token.Store(next)
		if err := os.WriteFile(file, []byte(next), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := c.Status(context.Background())
		var upstream *UpstreamError
		if !errors.As(err, &upstream) || upstream.StatusCode != 401 || strings.Contains(err.Error(), next) {
			t.Fatalf("unsafe upstream error: %v", err)
		}
	}
}

func TestDoesNotFollowRedirectOrLeakToken(t *testing.T) {
	var reached atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Store(true)
	}))
	defer target.Close()
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	})
	_, err := c.Status(context.Background())
	var upstream *UpstreamError
	if !errors.As(err, &upstream) || upstream.StatusCode != 302 || reached.Load() {
		t.Fatalf("redirect followed: reached=%v err=%v", reached.Load(), err)
	}
}

func TestRejectsInvalidURLsAndIDs(t *testing.T) {
	for _, raw := range []string{"ftp://localhost", "http://user:secret@localhost", "http://localhost?token=x", "http://localhost#fragment", "/relative"} {
		if _, err := New(raw, "token-file", time.Second); err == nil {
			t.Errorf("accepted URL %q", raw)
		}
	}
	var requests atomic.Int32
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) { requests.Add(1) })
	if _, err := c.Network(context.Background(), "../status"); err == nil {
		t.Fatal("accepted path traversal as network ID")
	}
	if _, err := c.Member(context.Background(), testNetworkID, "../status"); err == nil {
		t.Fatal("accepted path traversal as member ID")
	}
	if requests.Load() != 0 {
		t.Fatal("invalid IDs reached the controller")
	}
}

func TestBoundedMemberFanoutAndSortedResults(t *testing.T) {
	var current, maximum atomic.Int32
	revisions := make(map[string]int)
	for i := range 12 {
		revisions[fmt.Sprintf("%010x", i)] = 1
	}
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/member") {
			writeJSON(w, revisions)
			return
		}
		n := current.Add(1)
		defer current.Add(-1)
		for old := maximum.Load(); n > old; old = maximum.Load() {
			if maximum.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		writeJSON(w, Object{"authorized": true})
	})
	members, err := c.Members(context.Background(), testNetworkID)
	if err != nil || len(members) != 12 {
		t.Fatalf("members: %d %v", len(members), err)
	}
	if maximum.Load() > 4 {
		t.Fatalf("unbounded fanout: %d", maximum.Load())
	}
	for i, member := range members {
		if member["id"] != fmt.Sprintf("%010x", i) {
			t.Fatalf("unstable result order at %d: %+v", i, member)
		}
	}
}

func TestResponseValidation(t *testing.T) {
	for _, body := range []string{"not JSON", "null", `{"address":"abcdef1234"} {"extra":true}`, strings.Repeat("x", maxResponseBytes+1)} {
		t.Run(fmt.Sprintf("length-%d", len(body)), func(t *testing.T) {
			c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
			if _, err := c.Status(context.Background()); err == nil {
				t.Fatal("accepted invalid or oversized response")
			}
		})
	}
}
