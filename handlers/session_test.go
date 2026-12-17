package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"heat/app"
)

func TestSetSessionCookieUsesTTL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name       string
		ttl        time.Duration
		secure     bool
		wantMaxAge int
	}{
		{name: "custom ttl", ttl: 48 * time.Hour, secure: true, wantMaxAge: int((48 * time.Hour) / time.Second)},
		{name: "zero falls back to default", ttl: 0, secure: false, wantMaxAge: int(app.DefaultSessionTTL / time.Second)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			setSessionCookie(c, "session-token", tc.secure, tc.ttl)

			res := &http.Response{Header: http.Header{"Set-Cookie": w.Result().Header.Values("Set-Cookie")}}
			cookies := res.Cookies()
			if len(cookies) != 1 {
				t.Fatalf("Set-Cookie count = %d, want 1", len(cookies))
			}
			cookie := cookies[0]
			if cookie.Name != "session" || cookie.Value != "session-token" {
				t.Fatalf("cookie = %s=%q, want session=session-token", cookie.Name, cookie.Value)
			}
			if cookie.MaxAge != tc.wantMaxAge {
				t.Fatalf("cookie MaxAge = %d, want %d", cookie.MaxAge, tc.wantMaxAge)
			}
			if !cookie.HttpOnly || cookie.Secure != tc.secure || cookie.SameSite != http.SameSiteStrictMode {
				t.Fatalf("cookie flags = HttpOnly:%v Secure:%v SameSite:%v, want HttpOnly:true Secure:%v Strict", cookie.HttpOnly, cookie.Secure, cookie.SameSite, tc.secure)
			}
			if cookie.Path != "/" {
				t.Fatalf("cookie Path = %q, want /", cookie.Path)
			}
		})
	}
}
