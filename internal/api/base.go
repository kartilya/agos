package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// NormalizeBase turns what a person wrote for --base into the form the server
// uses: "" for the root of a host, otherwise a path that starts with a slash
// and does not end with one ("/agos", "/apps/agos"). "/agos", "/agos/" and
// "agos" are the same. It refuses, in plain words, anything that is not a
// plain path of letters, digits and . _ ~ - between slashes.
func NormalizeBase(raw string) (string, error) {
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("._~-/", r):
		default:
			return "", fmt.Errorf("--base %q has %s, which a base path cannot hold; use letters, digits and . _ ~ - between slashes, such as /agos", raw, describeRune(r))
		}
	}
	if raw == "" || raw == "/" {
		return "", nil
	}
	p := strings.TrimSuffix(strings.TrimPrefix(raw, "/"), "/")
	if strings.Contains(p, "..") {
		return "", fmt.Errorf("--base %q has \"..\" in it; give a plain path such as /agos", raw)
	}
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "":
			return "", fmt.Errorf("--base %q has an empty part between slashes; give a plain path such as /agos or /apps/agos", raw)
		case ".":
			return "", fmt.Errorf("--base %q has a \".\" part; give a plain path such as /agos", raw)
		}
	}
	return "/" + p, nil
}

func describeRune(r rune) string {
	switch {
	case r == ':':
		return "a colon (a scheme or host does not belong here)"
	case r == '?' || r == '#':
		return fmt.Sprintf("%q (a query or fragment does not belong here)", r)
	case r == ' ' || r == '\t' || r == '\n' || r == '\r':
		return "white space"
	case r < ' ' || r == 0x7f:
		return "a control character"
	}
	return fmt.Sprintf("the character %q", r)
}

// cookieNameFor is the session cookie's name: plain for the root, and for a
// base a name made from it, so two Agos on one host never read each other's.
func cookieNameFor(base string) string {
	if base == "" {
		return cookieName
	}
	sum := sha256.Sum256([]byte(base))
	return cookieName + "_" + hex.EncodeToString(sum[:4])
}

// cookiePath is where the session cookie is sent: the base and below.
func cookiePath(base string) string { return base + "/" }

// underBase serves h for paths under base with the base taken off, sends
// "base" to "base/", and answers 404 to everything else. With no base it is h.
func underBase(base string, h http.Handler) http.Handler {
	if base == "" {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case p == base:
			u := url.URL{Path: base + "/", RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, u.String(), http.StatusPermanentRedirect)
		case strings.HasPrefix(p, base+"/"):
			r2 := new(http.Request)
			*r2 = *r
			u2 := *r.URL
			u2.Path = p[len(base):]
			u2.RawPath = ""
			r2.URL = &u2
			h.ServeHTTP(w, r2)
		default:
			http.NotFound(w, r)
		}
	})
}
