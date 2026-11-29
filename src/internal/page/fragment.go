// Package page turns a documentation page served by Dash into Markdown: it
// finds the anchor in a load_url, cuts the matching section out of the HTML,
// converts it and splits it into chunks.
package page

import (
	"net/url"
	"strings"
)

// dashRefPrefix starts the fragment Dash puts on its load_urls:
// //dash_ref_{id}/{Type}/{Name}/{Index}.
const dashRefPrefix = "//dash_ref_"

// ParseFragment returns the HTML anchor a load_url points to. A Dash fragment
// //dash_ref_{id}/… gives the id; any other fragment is the anchor itself. The
// fragment is percent-decoded first, as in the Python server. No fragment, an
// empty fragment, an empty dash_ref id or a bad escape gives ok == false.
func ParseFragment(loadURL string) (anchor string, ok bool) {
	_, raw, found := strings.Cut(loadURL, "#")
	if !found {
		return "", false
	}
	fragment, err := url.PathUnescape(raw)
	if err != nil {
		return "", false
	}
	if rest, isRef := strings.CutPrefix(fragment, dashRefPrefix); isRef {
		fragment, _, _ = strings.Cut(rest, "/")
	}
	return fragment, fragment != ""
}
