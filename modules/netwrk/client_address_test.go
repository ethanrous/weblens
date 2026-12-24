package netwrk_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ethanrous/weblens/modules/netwrk"
	"github.com/stretchr/testify/assert"
)

func TestIsFromPrivateNetwork(t *testing.T) {
	const privatePeer = "192.168.1.20:5000"

	tests := []struct {
		name    string
		peer    string
		headers http.Header
		private bool
	}{
		{"loopback", "127.0.0.1:5000", nil, true},
		{"private ipv4", privatePeer, nil, true},
		{"private ipv6", "[fd12::1]:5000", nil, true},
		{"link-local with zone", "[fe80::1%en0]:5000", nil, true},
		{"ipv4-mapped private", "[::ffff:10.0.0.1]:5000", nil, true},
		{"private forwarded chain", privatePeer, http.Header{"X-Forwarded-For": {"10.0.0.5, 172.17.0.1"}}, true},
		{"private Forwarded", privatePeer, http.Header{"Forwarded": {`for=10.0.0.5;proto=https;by=203.0.113.7, For="[fd12::1]:4711", for="[fd12::2]"`}}, true},

		{"public peer", "203.0.113.7:5000", nil, false},
		{"public peer claiming private client", "[2001:db8::1]:5000", http.Header{"X-Forwarded-For": {"10.0.0.5"}}, false},
		{"ipv4-mapped public client behind private proxy", privatePeer, http.Header{"X-Forwarded-For": {"::ffff:203.0.113.7"}}, false},
		{"spoofed private entry before public client", privatePeer, http.Header{"X-Forwarded-For": {"10.0.0.5, 203.0.113.7"}}, false},
		{"public client in repeated header", privatePeer, http.Header{"X-Forwarded-For": {"10.0.0.5", "203.0.113.7"}}, false},
		{"headers disagree", privatePeer, http.Header{"X-Forwarded-For": {"10.0.0.5"}, "X-Real-Ip": {"203.0.113.7"}}, false},
		{"unparseable forwarded address", privatePeer, http.Header{"X-Forwarded-For": {"unknown"}}, false},
		{"public Forwarded after unclosed quote", privatePeer, http.Header{"Forwarded": {`for="10.0.0.5, proto=https;for=203.0.113.7`}}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			req.RemoteAddr = tt.peer
			req.Header = tt.headers

			assert.Equal(t, tt.private, netwrk.IsFromPrivateNetwork(req))
		})
	}
}
