package renderer

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"strconv"

	"github.com/kovetskiy/mark/v17/attachment"
	"github.com/kovetskiy/mark/v17/chrome"
	"github.com/kovetskiy/mark/v17/imageformat"
	"github.com/kovetskiy/mark/v17/internal/rendercheck"
	cmath "github.com/kovetskiy/mark/v17/math"
	cparser "github.com/kovetskiy/mark/v17/parser"
	"github.com/kovetskiy/mark/v17/stdlib"
	ctransformer "github.com/kovetskiy/mark/v17/transformer"
	"github.com/yuin/goldmark/v2/ast"
	extast "github.com/yuin/goldmark/v2/extension/ast"
	"github.com/yuin/goldmark/v2/renderer"
	"github.com/yuin/goldmark/v2/renderer/html"
	"github.com/yuin/goldmark/v2/util"
)

// MathConfig is how a math renderer draws formulas.
type MathConfig struct {
	// Browser rasterises formulas published as PNG. It belongs to whoever
	// created it, who closes it; nil fails the first PNG formula.
	Browser *chrome.Browser
	// Output is the image a formula is published as, PNG (the default) or
	// SVG. Scale multiplies the pixels of a PNG one, and is ignored for SVG.
	Output imageformat.Format
	Scale  float64
	// MacroApp, when not empty, publishes a formula as a macro of the LaTeX
	// Math app installed as "<app-id>/<environment-id>", wherever the macros
	// can carry it, and as an image of Output where they cannot.
	MacroApp string
	// ImageMaxWidth caps the width, in pixels, a formula is displayed at, its
	// height scaled to match; 0 is no limit.
	ImageMaxWidth int
}

// ConfluenceMathRenderer publishes a LaTeX formula as an image.
//
// Confluence has no math of its own and no way to load the stylesheet that
// KaTeX or MathJax HTML would need, so a formula is drawn as an image --
// PNG unless SVG is asked for -- and uploaded beside the page, the way a
// mermaid or d2 diagram is. The formula's
// source is kept as the image's alt text, which is what makes it findable by
// search and readable to a screen reader.
//
// With a MacroApp a formula is instead handed to one of the LaTeX Math app's
// macros, which typesets it in the reader's browser: a display formula to its
// block macro, and one in the run of a sentence to its inline macro.
type ConfluenceMathRenderer struct {
	ctx         context.Context
	Stdlib      *stdlib.Lib
	Attachments attachment.Attacher
	Math        MathConfig
	// attached remembers the formulas already queued for upload. The same
	// formula written twice on a page renders to the same file, and a renderer
	// lives for one document, so this keeps that one upload rather than one per
	// occurrence.
	attached map[string]bool
	// macros counts the macros written so far, which keeps the local id of a
	// formula written twice on a page from being the same twice.
	macros int
}

// NewConfluenceMathRenderer creates a new instance of the
// ConfluenceMathRenderer. ctx bounds the formulas it draws, as it does for
// NewConfluenceFencedCodeBlockRenderer.
func NewConfluenceMathRenderer(ctx context.Context, stdlib *stdlib.Lib, attachments attachment.Attacher, cfg MathConfig) html.Extension {
	return &ConfluenceMathRenderer{
		ctx:         ctx,
		Stdlib:      stdlib,
		Attachments: attachments,
		Math:        cfg,
		attached:    map[string]bool{},
	}
}

// RendererOptions implements html.Extension.
func (r *ConfluenceMathRenderer) RendererOptions(cfg *html.Config) []html.Option {
	return []html.Option{html.WithNodeRenderers(map[ast.NodeKind]html.NodeRenderer{
		cparser.KindMath:      nodeRenderer(r.renderMath),
		cparser.KindMathBlock: nodeRenderer(r.renderMathBlock),
	})}
}

// renderMathBlock publishes a display formula written on lines of its own. The
// picture is the same one an inline display formula gets; only where it sits on
// the page differs, and that is the block structure around it rather than
// anything here.
func (r *ConfluenceMathRenderer) renderMathBlock(writer util.BufWriter, source []byte, node ast.Node, entering bool, rc renderer.Context) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}

	n, ok := node.(*cparser.MathBlock)
	if !ok {
		return ast.WalkContinue, nil
	}

	if r.Math.MacroApp != "" && takesBlockMacro(n) {
		return r.writeMacro(writer, n.Equation, true, "ac:math:block")
	}

	return r.writeFormula(writer, n.Equation, true)
}

func (r *ConfluenceMathRenderer) renderMath(writer util.BufWriter, source []byte, node ast.Node, entering bool, rc renderer.Context) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}

	n := node.(*cparser.Math)

	if r.Math.MacroApp != "" && takesInlineMacro(n) {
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
	if text == nil || (text.Kind() != ast.KindParagraph && text.Kind() != ctransformer.KindTextBlock) {
		return false
	}

	for node := text.Parent(); node != nil; node = node.Parent() {
		switch node.Kind() {
		case ast.KindDocument:
			return true
		case ast.KindList, ast.KindListItem, ast.KindBlockquote, cparser.KindAdmonition,
			extast.KindTable, extast.KindTableHeader, extast.KindTableBody, extast.KindTableRow, extast.KindTableCell:
		default:
			return false
		}
	}

	return false
}

// writeMacro writes one of the LaTeX Math app's macros for one formula.
func (r *ConfluenceMathRenderer) writeMacro(writer util.BufWriter, equation []byte, display bool, template string) (ast.WalkStatus, error) {
	if err := rendercheck.MathMacroApp(r.Math.MacroApp); err != nil {
		return ast.WalkStop, fmt.Errorf("unable to publish a formula as a macro: %w", err)
	}

	// The app would show a broken formula as its own complaint, so the formula
	// is rendered once here, only to fail the run on the same mistakes the
	// picture does. Rendering an SVG needs no browser.
	if _, err := cmath.Process(orBackground(r.ctx), string(equation), cmath.Options{
		Display: display,
		Output:  imageformat.SVG,
	}); err != nil {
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
			r.Math.MacroApp,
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
	// The error math.Process returns names the formula it could not render,
	// which locates it better than a line number would: a formula has no
	// position of its own in the AST, and a document usually has few enough
	// formulas that the source is the clearer identifier.
	rendered, err := cmath.Process(orBackground(r.ctx), string(equation), cmath.Options{
		Display: display,
		Output:  r.Math.Output,
		Scale:   r.Math.Scale,
		Browser: r.Math.Browser,
	})
	if err != nil {
		return ast.WalkStop, err
	}

	if !r.attached[rendered.Filename] {
		r.attached[rendered.Filename] = true
		r.Attachments.Attach(rendered)
	}

	width, height := capSize(rendered.Width, rendered.Height, r.Math.ImageMaxWidth)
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

// capSize is width and height, pixel counts, scaled down together to be at
// most limit wide; a limit of 0 or less, or a size that is not in pixels,
// leaves them as they are.
func capSize(width, height string, limit int) (string, string) {
	capped := capWidth(width, limit)
	if capped == width {
		return width, height
	}

	w, _ := strconv.Atoi(width)
	h, err := strconv.Atoi(height)
	if err != nil {
		return capped, height
	}

	return capped, strconv.Itoa(int(math.Round(float64(h) * float64(limit) / float64(w))))
}
