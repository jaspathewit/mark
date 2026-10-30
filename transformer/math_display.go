package transformer

import (
	cparser "github.com/kovetskiy/mark/v16/parser"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// MathDisplayParagraphTransformer turns a paragraph that holds one display
// formula and nothing else into the block that formula is.
//
// "$$x$$" on a line of its own opens and closes on the same line, which the
// block parser leaves to the inline one, so it arrives as a paragraph around an
// inline formula. A picture does not mind -- it is centred in the paragraph --
// but a block macro inside a <p> is not set as a block, so with the macro
// format the paragraph is replaced. Only one at the top level of the page, in
// a list item, a quote or an admonition is, since those are the places the
// macro is published at all.
type MathDisplayParagraphTransformer struct{}

// NewMathDisplayParagraphTransformer creates a new MathDisplayParagraphTransformer instance.
func NewMathDisplayParagraphTransformer() *MathDisplayParagraphTransformer {
	return &MathDisplayParagraphTransformer{}
}

// Transform implements the parser.ASTTransformer interface.
func (t *MathDisplayParagraphTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	var lone []*cparser.Math

	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		switch node.Kind() {
		case ast.KindDocument, ast.KindList, ast.KindListItem, ast.KindBlockquote, cparser.KindAdmonition:
			return ast.WalkContinue, nil
		case ast.KindParagraph, ast.KindTextBlock:
			if math, ok := node.FirstChild().(*cparser.Math); ok && node.ChildCount() == 1 && math.Display {
				lone = append(lone, math)
			}
		}

		return ast.WalkSkipChildren, nil
	})

	// Replaced once the walk is over, since replacing a node under the walk
	// would lose its place among its siblings.
	for _, math := range lone {
		paragraph := math.Parent()
		block := cparser.NewMathBlock()
		block.Equation = math.Equation
		paragraph.Parent().ReplaceChild(paragraph.Parent(), paragraph, block)
	}
}
