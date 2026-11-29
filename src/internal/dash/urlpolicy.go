package dash

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// pagePrefix is the page allowlist: Dash's doc server serves every page
// under it (confirmed against Dash 8.2.0 in M0).
const pagePrefix = "/Dash/"

// Check is phase 1 of the load_url policy (design §10.2). It runs before
// any discovery or side effect and accepts only an http URL on a literal
// loopback host with an explicit port, whose decoded path is a plain path
// under the page allowlist. The target is rebuilt from the checked parts:
//
//	url.URL{Scheme: "http", Host: "127.0.0.1:<port>" or "[::1]:<port>", Path: <decoded u.Path>, RawQuery: u.RawQuery}
//
// u.Host is never copied, and the fragment is dropped. A rejection is a
// *dashapi.Error with InvalidInput and HintUseSearchURL; its message is a
// fixed text, so nothing from the input reaches it.
func Check(raw string) (target url.URL, err error) {
	u, perr := url.Parse(raw)
	if perr != nil {
		return url.URL{}, policyError("not a valid URL")
	}
	if u.Scheme != "http" {
		return url.URL{}, policyError("scheme must be http")
	}
	if u.User != nil || u.Opaque != "" {
		return url.URL{}, policyError("user info and opaque URLs are not allowed")
	}
	host, err := checkHost(u)
	if err != nil {
		return url.URL{}, err
	}
	if err := checkPath(u.Path); err != nil {
		return url.URL{}, err
	}
	return url.URL{Scheme: "http", Host: host, Path: u.Path, RawQuery: u.RawQuery}, nil
}

// checkHost accepts the literal hostnames 127.0.0.1, ::1 and localhost with
// a decimal port in 1-65535 and no leading zero, and returns the target
// host. localhost becomes 127.0.0.1, so no name from the input is ever
// resolved. u.Host must be exactly the literal and the port, which also
// refuses a bracketed IPv4 literal and anything else url.Parse lets through.
func checkHost(u *url.URL) (string, error) {
	hostname, port := u.Hostname(), u.Port()
	if !validPort(port) {
		return "", policyError("port must be a decimal number in 1-65535 with no leading zero")
	}
	var ip string
	switch hostname {
	case "127.0.0.1", "localhost":
		ip = "127.0.0.1"
	case "::1":
		ip = "::1"
	default:
		return "", policyError("host must be 127.0.0.1, ::1 or localhost")
	}
	if u.Host != net.JoinHostPort(hostname, port) {
		return "", policyError("host must be 127.0.0.1, ::1 or localhost")
	}
	return net.JoinHostPort(ip, port), nil
}

// validPort reports whether p is a decimal port in 1-65535 with no leading
// zero.
func validPort(p string) bool {
	if p == "" || len(p) > 5 || p[0] == '0' {
		return false
	}
	for i := range len(p) {
		if p[i] < '0' || p[i] > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535
}

// checkPath applies the rules for the decoded path p, in the order of
// design §10.2.
func checkPath(p string) error {
	if !utf8.ValidString(p) {
		return policyError("path is not valid UTF-8")
	}
	if strings.Contains(p, `\`) || strings.Contains(p, "//") {
		return policyError(`path must not contain \ or //`)
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "." || seg == ".." {
			return policyError("path must not contain . or .. segments")
		}
	}
	lower := strings.ToLower(p)
	for _, esc := range []string{"%2e", "%2f", "%5c"} {
		if strings.Contains(lower, esc) {
			return policyError("path must not contain encoded ., / or \\")
		}
	}
	if isAPIEndpoint(p) {
		return policyError("path is a Dash API endpoint, not a page")
	}
	if !strings.HasPrefix(p, pagePrefix) {
		return policyError("path must start with " + pagePrefix)
	}
	return nil
}

// isAPIEndpoint reports whether p is one of Dash's API endpoints. The
// allowlist already excludes them; the explicit check keeps the rule if the
// allowlist ever widens.
func isAPIEndpoint(p string) bool {
	return p == "/health" || p == "/search" || strings.HasPrefix(p, "/docsets/")
}

// policyError is the one rejection Check returns.
func policyError(reason string) *dashapi.Error {
	return &dashapi.Error{
		Kind: dashapi.InvalidInput,
		Msg:  "invalid load_url: " + reason + ".",
		Hint: dashapi.HintUseSearchURL,
	}
}
