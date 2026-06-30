package clients

import (
	"net/http"
	"testing"
)

func transport(t *testing.T, c *http.Client) *http.Transport {
	t.Helper()
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T, want *http.Transport", c.Transport)
	}
	return tr
}

func TestNewClient_NoProxy(t *testing.T) {
	c, err := NewClient("")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if c.Timeout != defaultTimeout {
		t.Fatalf("timeout = %v, want %v", c.Timeout, defaultTimeout)
	}
	if tr := transport(t, c); tr.Proxy != nil {
		t.Fatal("expected no proxy configured")
	}
}

func TestNewClient_WithProxy(t *testing.T) {
	c, err := NewClient("http://proxy.example:8080")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	tr := transport(t, c)
	if tr.Proxy == nil {
		t.Fatal("expected proxy to be configured")
	}

	req, _ := http.NewRequest(http.MethodGet, "http://target.example", nil)
	u, err := tr.Proxy(req)
	if err != nil {
		t.Fatalf("proxy resolver error: %v", err)
	}
	if u == nil || u.Host != "proxy.example:8080" {
		t.Fatalf("proxy host = %v, want proxy.example:8080", u)
	}
}

func TestNewClient_InvalidProxyReturnsError(t *testing.T) {
	c, err := NewClient("://not-a-url")
	if err == nil {
		t.Fatal("invalid proxy URL should return an error")
	}
	if c != nil {
		t.Fatal("expected no client when proxy URL is invalid")
	}
}
