package util

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestClientIPTrustsOnlyWhatTheProxyAdded(t *testing.T) {
	cases := []struct {
		name    string
		headers []string
		want    string
	}{
		{"overwritten", []string{"113.88.12.34"}, "113.88.12.34"},
		// The client claimed 1.2.3.4; the proxy appended the peer it saw.
		{"appended", []string{"1.2.3.4, 113.88.12.34"}, "113.88.12.34"},
		{"spaces", []string{" 1.2.3.4 ,  240e::1 "}, "240e::1"},
		// The client sent its own header line; the proxy added another after it.
		{"two lines", []string{"1.2.3.4", "113.88.12.34"}, "113.88.12.34"},
		{"missing", nil, ""},
		{"not an address", []string{"1.2.3.4, nope"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/", nil)
			for _, h := range tc.headers {
				c.Request.Header.Add("X-Forwarded-For", h)
			}
			ip, err := (&Api{ProxyHeader: "X-Forwarded-For"}).GetClientIP(c)
			if ip != tc.want || (tc.want == "") != (err != nil) {
				t.Fatalf("ip = %q, err = %v", ip, err)
			}
		})
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/", nil)
	if ip, err := (&Api{}).GetClientIP(c); err != nil || ip != "192.0.2.1" {
		t.Fatalf("no proxy: ip = %q, err = %v", ip, err)
	}
}
