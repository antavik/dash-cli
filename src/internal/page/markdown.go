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
// ToMarkdown modifies n: the converter removes the dropped elements from the
// tree before it renders.
func ToMarkdown(n *html.Node) (string, error) {
	conv := converter.NewConverter(
		converter.WithPlugins(
			base.NewBasePlugin(),
			commonmark.NewCommonmarkPlugin(
				commonmark.WithLinkEmptyHrefBehavior(commonmark.LinkBehaviorSkip),
				commonmark.WithLinkEmptyContentBehavior(commonmark.LinkBehaviorSkip),
			),
			table.NewTablePlugin(),
		),
	)
	conv.Register.TagType("img", converter.TagTypeRemove, converter.PriorityEarly)

	md, err := conv.ConvertNode(n)
	if err != nil {
		return "", fmt.Errorf("convert to markdown: %w", err)
	}
	return string(md), nil
}
