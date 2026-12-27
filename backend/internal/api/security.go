// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
)

// contentSecurityPolicy lets the UI load only what FinDiff itself serves. A
// script, frame or request to any other site is refused by the browser, so text
// from a monitored database could not run or send anything even if a page ever
// failed to escape it. Styles allow inline because components set style attributes.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; " +
	"font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin") // share links carry their token in the address
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store") // a handler may still choose its own
		}
		next.ServeHTTP(w, r)
	})
}

// refuseOtherSites blocks changes started by a page of another site. The session
// cookie is SameSite=Lax, but browsers treat every port of a host and every
// subdomain as the "same site", so another app next to FinDiff could still post
// to it with the user's cookie. Browsers state where a request comes from in
// Sec-Fetch-Site, but over plain HTTP only for localhost; there the address in
// Origin decides. Tools such as curl send neither and are not affected.
func refuseOtherSites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			site, origin := r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Origin")
			if site == "cross-site" || site == "same-site" {
				writeError(w, http.StatusForbidden, "this request came from another site and was refused")
				return
			}
			if site == "" && origin != "" && !ownOrigin(r, origin) {
				writeError(w, http.StatusForbidden, "this request came from another site and was refused; if you open FinDiff through a proxy, set FINDIFF_PUBLIC_URL to the address you open")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ownOrigin compares host and port of the page that sent a request with the address
// the request was sent to and with FINDIFF_PUBLIC_URL, for proxies that change Host.
func ownOrigin(r *http.Request, origin string) bool {
	from, err := url.Parse(origin)
	if err != nil || from.Host == "" { // also "null", from sandboxed pages and files
		return false
	}
	page := hostPort(from.Host, from.Scheme == "https")
	if page == hostPort(r.Host, sessionCookieSecure(r)) {
		return true
	}
	public, err := url.Parse(os.Getenv("FINDIFF_PUBLIC_URL"))
	return err == nil && public.Host != "" && page == hostPort(public.Host, public.Scheme == "https")
}

func hostPort(host string, https bool) string {
	host = strings.ToLower(host)
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	if https {
		return host + ":443"
	}
	return host + ":80"
}

const (
	maxPublicBody = 64 << 10 // before sign-in: a name, a password, a code
	maxJSONBody   = 8 << 20
	maxSheetBody  = 64 << 20 // a filled-in mapping template
)

// limitBody caps request bodies, so nobody can fill the memory or the disk with
// one request. Dumps and Copilot files have their own configurable limits.
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, limit := r.URL.Path, int64(maxJSONBody)
		switch {
		case p == "/api/dumps/upload", strings.HasPrefix(p, "/api/ai/conversations/") && strings.HasSuffix(p, "/attachments"):
			limit = 0
		case strings.HasSuffix(p, "/mapping-template"):
			limit = maxSheetBody
		case strings.HasPrefix(p, "/api/auth/"), strings.HasPrefix(p, "/api/shared/"):
			limit = maxPublicBody
		}
		if limit > 0 && r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

// sharePath matches the token of a share link, in the page and in the API.
var sharePath = regexp.MustCompile(`^(/api)?/shared/[^/?]+`)

// loggedURI is the address written to the request log: without the parts that
// are credentials themselves (share tokens, download tickets, sign-in codes).
func loggedURI(uri string) string {
	uri = sharePath.ReplaceAllString(uri, "$1/shared/[hidden]")
	if strings.HasPrefix(uri, "/api/shared/") || strings.HasPrefix(uri, "/api/auth/") {
		if i := strings.IndexByte(uri, '?'); i >= 0 {
			uri = uri[:i] + "?[hidden]"
		}
	}
	return uri
}

type safeLogFormatter struct{ middleware.LogFormatter }

func (f safeLogFormatter) NewLogEntry(r *http.Request) middleware.LogEntry {
	c := *r
	c.RequestURI = loggedURI(r.RequestURI)
	return f.LogFormatter.NewLogEntry(&c)
}

func requestLogger() func(http.Handler) http.Handler {
	return middleware.RequestLogger(safeLogFormatter{&middleware.DefaultLogFormatter{Logger: log.New(os.Stdout, "", log.LstdFlags)}})
}

// sessionCookieSecure reports whether this browser reached FinDiff over HTTPS, so
// the session cookie can be kept off plain HTTP. It looks at the request and not
// only at FINDIFF_PUBLIC_URL: someone who opens http://10.0.0.5:8080 directly
// would otherwise get a cookie their browser drops, and could not sign in.
func sessionCookieSecure(r *http.Request) bool {
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		return true
	}
	u, err := url.Parse(os.Getenv("FINDIFF_PUBLIC_URL"))
	return err == nil && u.Scheme == "https" && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}
