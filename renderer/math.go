package renderer

import (
	"crypto/sha256"
	"fmt"

	"github.com/kovetskiy/mark/v16/attachment"
	cmath "github.com/kovetskiy/mark/v16/math"
	cparser "github.com/kovetskiy/mark/v16/parser"
	"github.com/kovetskiy/mark/v16/stdlib"
	"github.com/kovetskiy/mark/v16/types"
	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

// ConfluenceMathRenderer publishes a LaTeX formula as an image.
//
// Confluence has no math of its own and no way to load the stylesheet that
// KaTeX or MathJax HTML would need, so a formula is rendered to SVG and
// uploaded beside the page, the way a mermaid or d2 diagram is. The formula's
// source is kept as the image's alt text, which is what makes it findable by
// search and readable to a screen reader.
//
// With the macro format a formula is instead handed to one of the LaTeX Math
// app's macros, which typesets it in the reader's browser: a display formula to
// its block macro, and one in the run of a sentence to its inline macro.
type ConfluenceMathRenderer struct {
	Stdlib      *stdlib.Lib
	Attachments attachment.Attacher
	MarkConfig  types.MarkConfig
	// attached remembers the formulas already queued for upload. The same
	// formula written twice on a page renders to the same file, and a renderer
	// lives for one document, so this keeps that one upload rather than one per
	// occurrence.
	attached map[string]bool
	// macros counts the macros written so far, which keeps the local id of a
	// formula written twice on a page from being the same twice.
	macros int
}

// NewConfluenceMathRenderer creates a new instance of the ConfluenceMathRenderer.
func NewConfluenceMathRenderer(stdlib *stdlib.Lib, attachments attachment.Attacher, cfg types.MarkConfig) renderer.NodeRenderer {
	return &ConfluenceMathRenderer{
		Stdlib:      stdlib,
		Attachments: attachments,
		MarkConfig:  cfg,
		attached:    map[string]bool{},
	}
}

// RegisterFuncs implements NodeRenderer.RegisterFuncs .
func (r *ConfluenceMathRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(cparser.KindMath, r.renderMath)
	reg.Register(cparser.KindMathBlock, r.renderMathBlock)
}

// renderMathBlock publishes a display formula written on lines of its own. The
// picture is the same one an inline display formula gets; only where it sits on
// the page differs, and that is the block structure around it rather than
// anything here.
func (r *ConfluenceMathRenderer) renderMathBlock(writer util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}

	n, ok := node.(*cparser.MathBlock)
	if !ok {
		return ast.WalkContinue, nil
	}

	if r.MarkConfig.MathFormat == cmath.FormatMacro && takesBlockMacro(n) {
		return r.writeMacro(writer, n.Equation, true, "ac:math:block")
	}

	return r.writeFormula(writer, n.Equation, true)
}

func (r *ConfluenceMathRenderer) renderMath(writer util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}

	n := node.(*cparser.Math)

	if r.MarkConfig.MathFormat == cmath.FormatMacro && takesInlineMacro(n) {
		return r.writeMacro(writer, n.Equation, n.Display, "ac:math:inline")
	}

	return r.writeFormula(writer, n.Equation, n.Display)
}

// takesBlockMacro reports whether a display formula is somewhere the block
// macro is published: at the top level of the page, or inside lists, quotes
// and admonitions. A quote published as an info or note macro -- a GitHub
// alert, or one opening with a legacy "Info:"-style marker -- is a quote here.
func takesBlockMacro(n ast.Node) bool {
	for node := n.Parent(); node != nil; node = node.Parent() {
		switch node.Kind() {
		case ast.KindDocument:
			return true
		case ast.KindList, ast.KindListItem, ast.KindBlockquote, cparser.KindAdmonition:
		default:
			return false
		}
	}

	return false
}

// takesInlineMacro reports whether a formula is somewhere the inline macro is
// published: directly in a paragraph, or a tight list item's text, that sits
// at the top level of the page or inside lists, quotes, admonitions and table
// cells. A quote published as an info or note macro -- a GitHub alert, or one
// opening with a legacy "Info:"-style marker -- counts as an admonition.
//
// ADF carries no marks on an inline extension, so a formula inside emphasis or
// a link is not.
func takesInlineMacro(n ast.Node) bool {
	text := n.Parent()
	if text == nil || (text.Kind() != ast.KindParagraph && text.Kind() != ast.KindTextBlock) {
		return false
	}

	for node := text.Parent(); node != nil; node = node.Parent() {
		switch node.Kind() {
		case ast.KindDocument:
			return true
		case ast.KindList, ast.KindListItem, ast.KindBlockquote, cparser.KindAdmonition,
			extast.KindTable, extast.KindTableHeader, extast.KindTableRow, extast.KindTableCell:
		default:
			return false
		}
	}

	return false
}

// writeMacro writes one of the LaTeX Math app's macros for one formula.
func (r *ConfluenceMathRenderer) writeMacro(writer util.BufWriter, equation []byte, display bool, template string) (ast.WalkStatus, error) {
	if err := cmath.CheckMacroApp(r.MarkConfig.MathMacroApp); err != nil {
		return ast.WalkStop, fmt.Errorf("unable to publish a formula as a macro: %w", err)
	}

	// The app would show a broken formula as its own complaint, so the formula
	// is rendered once here, only to fail the run on the same mistakes the
	// picture does. Rendering an SVG needs no browser.
	if _, err := cmath.Process(string(equation), display, cmath.FormatSVG, 0); err != nil {
		return ast.WalkStop, err
	}

	r.macros++

	err := r.Stdlib.Templates.ExecuteTemplate(
		writer,
		template,
		struct {
			App     string
			LocalID string
			Body    string
		}{
			r.MarkConfig.MathMacroApp,
			macroLocalID(equation, r.macros),
			string(equation),
		},
	)
	if err != nil {
		return ast.WalkStop, err
	}

	if template == "ac:math:block" {
		_ = writer.WriteByte('\n')
	}

	return ast.WalkContinue, nil
}

// macroLocalID is the UUID Confluence identifies a macro on a page by.
//
// It is derived from the formula and its place among the page's macros rather
// than drawn at random, so republishing an unchanged page writes an unchanged
// body; the place keeps two copies of one formula apart.
func macroLocalID(equation []byte, n int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s", n, equation))

	// Version 8, the RFC 9562 layout for an identifier made some other way,
	// and its variant bits.
	sum[6] = sum[6]&0x0f | 0x80
	sum[8] = sum[8]&0x3f | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// writeFormula renders one formula and writes the ac:image that shows it.
func (r *ConfluenceMathRenderer) writeFormula(writer util.BufWriter, equation []byte, display bool) (ast.WalkStatus, error) {
	// A formula the macro cannot carry is published as the vector picture,
	// which is the nearer of the two to what the macro would have shown.
	format := r.MarkConfig.MathFormat
	if format == cmath.FormatMacro {
		format = cmath.FormatSVG
	}

	// The error math.Process returns names the formula it could not render,
	// which locates it better than a line number would: a formula has no
	// position of its own in the AST, and a document usually has few enough
	// formulas that the source is the clearer identifier.
	rendered, err := cmath.Process(string(equation), display, format, r.MarkConfig.MathScale)
	if err != nil {
		return ast.WalkStop, err
	}

	if !r.attached[rendered.Filename] {
		r.attached[rendered.Filename] = true
		r.Attachments.Attach(rendered)
	}

	width, height := rendered.Width, rendered.Height
	align := "center"
	if !display {
		align = ""
	}

	err = r.Stdlib.Templates.ExecuteTemplate(
		writer,
		"ac:image",
		struct {
			Align          string
			Layout         string
			OriginalWidth  string
			OriginalHeight string
			Width          string
			Height         string
			Title          string
			Alt            string
			Attachment     string
			Url            string
			Inline         bool
		}{
			align,
			align,
			rendered.Width,
			rendered.Height,
			width,
			height,
			"",
			string(equation),
			rendered.Filename,
			"",
			false,
		},
	)
	if err != nil {
		return ast.WalkStop, err
	}

	return ast.WalkContinue, nil
}
