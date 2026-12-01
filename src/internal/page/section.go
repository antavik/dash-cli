package page

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// ExtractSection returns the part of doc that anchor points to:
//
//  1. the element with that id or, failing that, the <a> with that name,
//     ignoring elements the converter removes (script, template, img, ...);
//  2. a heading gives the heading plus its following siblings up to the next
//     heading of the same or a higher level, moved into a new <div>;
//  3. a thin element (a, span) right before a heading gives that heading's
//     section; otherwise its nearest div, section, article or li ancestor;
//  4. any other element is returned as it is;
//  5. otherwise (anchor "", not found, or a thin element with no such
//     ancestor) the body without its nav, aside, header and footer elements.
//
// ExtractSection modifies doc: rule 2 moves nodes out of it and rule 5 removes
// nodes from it. Parse a fresh doc for every call.
func ExtractSection(doc *html.Node, anchor string) *html.Node {
	if anchor != "" {
		if section := anchorSection(doc, anchor); section != nil {
			return section
		}
	}
	return strippedBody(doc)
}

// anchorSection applies rules 1–4, or returns nil when they find nothing.
func anchorSection(doc *html.Node, anchor string) *html.Node {
	// An element the converter removes never matches: ToMarkdown renders it
	// as nothing, and the not-found fallback gives the page instead.
	el := findElement(doc, func(n *html.Node) bool { return !skippedByConverter(n) && attr(n, "id") == anchor })
	if el == nil {
		el = findElement(doc, func(n *html.Node) bool { return n.DataAtom == atom.A && attr(n, "name") == anchor })
	}
	switch {
	case el == nil:
		return nil
	case headingLevel(el) > 0:
		return headingSection(el)
	case isThin(el):
		if h := headingAfter(el); h != nil {
			return headingSection(h)
		}
		for p := el.Parent; p != nil; p = p.Parent {
			switch p.DataAtom {
			case atom.Div, atom.Section, atom.Article, atom.Li:
				return p
			}
		}
		return nil
	default:
		return el
	}
}

// headingSection moves h and its following siblings, up to the next heading of
// the same or a higher level, into a new div.
func headingSection(h *html.Node) *html.Node {
	level := headingLevel(h)
	var nodes []*html.Node
	for n := h; n != nil; n = n.NextSibling {
		if n != h {
			if l := headingLevel(n); l > 0 && l <= level {
				break
			}
		}
		nodes = append(nodes, n)
	}
	section := &html.Node{Type: html.ElementNode, DataAtom: atom.Div, Data: "div"}
	for _, n := range nodes {
		n.Parent.RemoveChild(n)
		section.AppendChild(n)
	}
	return section
}

// headingAfter returns the heading that directly follows el, skipping
// whitespace, comments and empty thin elements (Dash often puts several
// dashAnchor links in a row before a heading), or nil.
func headingAfter(el *html.Node) *html.Node {
	for n := el.NextSibling; n != nil; n = n.NextSibling {
		switch {
		case n.Type == html.CommentNode:
		case n.Type == html.TextNode && strings.TrimSpace(n.Data) == "":
		case isThin(n) && n.FirstChild == nil:
		case headingLevel(n) > 0:
			return n
		default:
			return nil
		}
	}
	return nil
}

// strippedBody removes nav, aside, header and footer elements from doc and
// returns its body, or doc itself if it has no body.
func strippedBody(doc *html.Node) *html.Node {
	var noise []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Nav, atom.Aside, atom.Header, atom.Footer:
				noise = append(noise, n)
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	for _, n := range noise {
		n.Parent.RemoveChild(n)
	}
	if body := findElement(doc, func(n *html.Node) bool { return n.DataAtom == atom.Body }); body != nil {
		return body
	}
	return doc
}

// findElement returns the first element at or under n, in document order,
// for which match is true, or nil.
func findElement(n *html.Node, match func(*html.Node) bool) *html.Node {
	if n.Type == html.ElementNode && match(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findElement(c, match); found != nil {
			return found
		}
	}
	return nil
}

// headingLevel returns 1–6 for an h1–h6 element and 0 for any other node.
func headingLevel(n *html.Node) int {
	if n.Type != html.ElementNode {
		return 0
	}
	switch n.DataAtom {
	case atom.H1:
		return 1
	case atom.H2:
		return 2
	case atom.H3:
		return 3
	case atom.H4:
		return 4
	case atom.H5:
		return 5
	case atom.H6:
		return 6
	}
	return 0
}

// isThin reports whether n is an a or span element: an anchor marker rather
// than content worth returning on its own.
func isThin(n *html.Node) bool {
	return n.Type == html.ElementNode && (n.DataAtom == atom.A || n.DataAtom == atom.Span)
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}
