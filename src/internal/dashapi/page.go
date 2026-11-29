package dashapi

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
)

// htmlLimit caps the body of a documentation page (design §7.1).
const htmlLimit = 16 << 20

// Page fetches a documentation page from Dash's doc server. target comes
// from dash.Check: http, a loopback IP literal and the load_url's own port,
// the decoded path and the raw query. Page checks the host again and refuses
// anything but 127.0.0.1 or [::1] with a port, before sending anything. The
// request is rebuilt from the checked parts, so Go re-escapes the path and
// the raw query goes out unchanged. A 404 or a dial error means the load_url
// is stale.
func (c *Client) Page(ctx context.Context, target url.URL) ([]byte, error) {
	if !loopbackTarget(target) {
		return nil, &Error{
			Kind: InvalidInput,
			Msg:  fmt.Sprintf("Refusing to load %q: a page must be on 127.0.0.1 or [::1] over http.", Printable(target.String())),
			Hint: HintUseSearchURL,
		}
	}
	u := url.URL{Scheme: "http", Host: target.Host, Path: target.Path, RawQuery: target.RawQuery}
	return c.do(ctx, "page", u, htmlLimit)
}

// loopbackTarget reports whether target is a plain http URL whose host is
// exactly one of the two loopback IP literals with a decimal port. Names,
// other spellings of loopback, zones, user info and opaque URLs fail.
func loopbackTarget(target url.URL) bool {
	if target.Scheme != "http" || target.Opaque != "" || target.User != nil {
		return false
	}
	host, port, err := net.SplitHostPort(target.Host)
	if err != nil || (host != "127.0.0.1" && host != "::1") {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == port
}
