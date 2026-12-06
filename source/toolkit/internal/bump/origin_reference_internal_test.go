package bump

import (
	"strings"
	"testing"
	"unicode"

	neturl "net/url"

	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// originOfByIndex is originOf written as index arithmetic over the url. It is
// the reference the parsing implementation must agree with on every input.
func originOfByIndex(url string) (string, bool) {
	url = sourcestore.TransportURL(url)
	if strings.ContainsAny(url, "?#\\") || strings.IndexFunc(url, unicode.IsSpace) >= 0 {
		return "", false
	}
	scheme, host := "https", ""
	if i := strings.Index(url, "://"); i >= 0 {
		scheme = strings.ToLower(url[:i])
		if scheme == "file" {
			return url, true
		}
		u, err := neturl.Parse(url)
		if err != nil {
			return "", false
		}
		host = u.Hostname()
		auth := url[i+3:]
		if j := strings.IndexByte(auth, '/'); j >= 0 {
			auth = auth[:j]
		}
		if j := strings.LastIndexByte(auth, '@'); j >= 0 {
			auth = auth[j+1:]
		}
		naive := auth
		if strings.HasPrefix(naive, "[") {
			if j := strings.IndexByte(naive, ']'); j >= 0 {
				naive = naive[1:j]
			}
		} else if j := strings.LastIndexByte(naive, ':'); j >= 0 {
			naive = naive[:j]
		}
		if !strings.EqualFold(host, naive) {
			return "", false
		}
	} else if c := strings.IndexByte(url, ':'); c >= 0 && (strings.IndexByte(url, '/') < 0 || c < strings.IndexByte(url, '/')) {
		scheme, host = "ssh", url[:c]
		if j := strings.LastIndexByte(host, '@'); j >= 0 {
			host = host[j+1:]
		}
	} else {
		host = url
		if j := strings.IndexByte(host, '/'); j >= 0 {
			host = host[:j]
		}
		if strings.IndexByte(host, '@') >= 0 {
			return "", false
		}
	}
	if host == "" {
		return "", false
	}
	return scheme + "://" + strings.ToLower(host), true
}

func TestOriginOfAgreesWithItsIndexArithmeticReferenceOnEveryShapeOfURL(t *testing.T) {
	schemes := []string{"", "https://", "HTTP://", "ssh://", "git://", "file://", "://", "x://"}
	users := []string{"", "git@", "u:p@", "@", "a@b@"}
	hosts := []string{"", "github.com", "GitHub.COM", "[::1]", "[::1", "::1", "a%2Eb", "%zz", "a b", "evil.example"}
	ports := []string{"", ":", ":443", ":8443", ":port", "::", ":1:2"}
	paths := []string{"", "/o/r.git", "/", "/o@x", ":o/r.git", ":repo", "/o:x", "?q", "#f", "\\x", " x"}
	n := 0
	for _, sc := range schemes {
		for _, us := range users {
			for _, h := range hosts {
				for _, po := range ports {
					for _, pa := range paths {
						u := sc + us + h + po + pa
						gotO, gotOK := originOf(u)
						wantO, wantOK := originOfByIndex(u)
						if gotO != wantO || gotOK != wantOK {
							t.Errorf("originOf(%q) = %q, %v; the index-arithmetic reference gives %q, %v", u, gotO, gotOK, wantO, wantOK)
						}
						n++
					}
				}
			}
		}
	}
	for _, u := range []string{"", ":", "/", "@", ":x", "/x", "://x", "x@", "@:x", "git@host/path", "git@host:path", "git@host", "evil.example:x@github.com/o/r.git/stacks/s.yaml"} {
		gotO, gotOK := originOf(u)
		wantO, wantOK := originOfByIndex(u)
		if gotO != wantO || gotOK != wantOK {
			t.Errorf("originOf(%q) = %q, %v; the index-arithmetic reference gives %q, %v", u, gotO, gotOK, wantO, wantOK)
		}
	}
	if n < 10000 {
		t.Fatalf("only %d urls compared", n)
	}
}
