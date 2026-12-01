package page

import (
	"fmt"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"
	"golang.org/x/net/html"
)

// ToMarkdown converts n and its descendants to Markdown. Tables stay Markdown
// tables, code blocks stay fenced, links are kept and images are dropped, as
// are script, style and other non-content elements.
//
// A link with no href (such as the dashAnchor that Dash docset generators put
// before each entry) or with no content left (an image link, once the image is
// dropped) renders as its content alone, never as an empty "[]()". In-page
// "#id" links are kept. Prose keeps the library's smart escaping and its
// "&lt;"/"&gt;" for "<" and ">"; code is verbatim. Design section 10.1 records
// why.
//
// Template contents are dropped like images. Table cells get a single space of
// padding, not padding to the widest cell of their column, so the output grows
// with the input rather than with rows times the widest cell.
//
// Before converting, ToMarkdown checks that the converter's worst-case time
// and memory stay bounded (security audit A-102), and checks again once the
// converter's pre-render passes have rewritten the tree; for a page that would
// exceed them it returns "" and an error wrapping ErrTooComplex. An n the
// converter removes (a comment, script, style, img, template or other dropped
// element) renders as "": the converter would only detach it and render its
// children, which the check skips.
//
// ToMarkdown modifies n: it detaches n from its parent, so the converter's
// passes cannot reach the rest of the document, colspan and rowspan values
// above 1000 are clamped to 1000, and the converter rewrites the tree before
// it renders (removing dropped elements, merging adjacent bold elements, ...).
// Neither n nor the document it came from should be used afterwards.
func ToMarkdown(n *html.Node) (string, error) {
	// The pre-render passes walk neighbours and ancestors without stopping at
	// the root: MergeAdjacent would merge content after n into n, and
	// RemoveRedundant would unwrap n into a matching ancestor.
	if n.Parent != nil {
		n.Parent.RemoveChild(n)
	}
	if skippedByConverter(n) {
		return "", nil
	}
	if err := checkComplexity(n); err != nil {
		return "", fmt.Errorf("convert to markdown: %w", err)
	}
	conv := converter.NewConverter(
		converter.WithPlugins(
			base.NewBasePlugin(),
			commonmark.NewCommonmarkPlugin(
				commonmark.WithLinkEmptyHrefBehavior(commonmark.LinkBehaviorSkip),
				commonmark.WithLinkEmptyContentBehavior(commonmark.LinkBehaviorSkip),
			),
			table.NewTablePlugin(table.WithCellPaddingBehavior(table.CellPaddingBehaviorMinimal)),
		),
	)
	// skippedByConverter lists the same elements; keep the two in sync.
	conv.Register.TagType("img", converter.TagTypeRemove, converter.PriorityEarly)
	conv.Register.TagType("template", converter.TagTypeRemove, converter.PriorityEarly)

	// Re-check the tree the passes produced. On failure, empty it so the
	// converter renders nothing, and report the error after it returns.
	var recheckErr error
	conv.Register.PreRenderer(func(_ converter.Context, root *html.Node) {
		if err := checkComplexity(root); err != nil {
			recheckErr = err
			for c := root.FirstChild; c != nil; c = root.FirstChild {
				root.RemoveChild(c)
			}
		}
	}, recheckPriority)

	md, err := conv.ConvertNode(n)
	if err != nil {
		return "", fmt.Errorf("convert to markdown: %w", err)
	}
	if recheckErr != nil {
		return "", fmt.Errorf("convert to markdown: %w", recheckErr)
	}
	return string(md), nil
}

// recheckPriority runs the guard's second check after every pre-render pass
// of the plugins ToMarkdown registers: the latest is commonmark's list end
// comments, at converter.PriorityLate+100 (html-to-markdown v2.5.2).
const recheckPriority = converter.PriorityLate + 1000
