package markdown_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/kovetskiy/mark/v17/attachment"
	"github.com/kovetskiy/mark/v17/imageformat"
	"github.com/kovetskiy/mark/v17/markdown"
	"github.com/kovetskiy/mark/v17/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// compileMath compiles with the vector format, which every test that is not
// about the format itself should use: it is the same storage format either way,
// and it does not start a browser.
func compileMath(t *testing.T, source string, features ...string) (string, []attachment.Attachment, error) {
	t.Helper()

	lib, err := stdlib.New(context.Background(), nil)
	require.NoError(t, err)

	return markdown.CompileMarkdown(t.Context(), []byte(source), lib, "testdata/test.md", markdown.Options{
		Features:   features,
		MathOutput: "svg",
	})
}

// TestMathFeature covers what a formula becomes.
//
// It is an uploaded SVG rather than markup, because Confluence has no math of
// its own and cannot load the stylesheet that KaTeX or MathJax HTML needs. What
// that markup did instead was publish every formula three times -- as MathML,
// as its LaTeX source, and as a pile of unstyled spans -- which is what this
// feature replaced.
func TestMathFeature(t *testing.T) {
	actual, attachments, err := compileMath(t, "An $E = mc^2$ formula.\n", "math")
	require.NoError(t, err)
	assertWellFormed(t, actual)

	require.Len(t, attachments, 1)
	assert.True(t, strings.HasSuffix(attachments[0].Filename, ".svg"))
	assert.Contains(t, actual, `<ri:attachment ri:filename="`+attachments[0].Filename+`"/>`)
	assert.Contains(t, actual, `ac:original-width="`+attachments[0].Width+`"`)

	assert.NotContains(t, actual, "katex", "no stylesheet-dependent markup survives")
	assert.NotContains(t, actual, "<math", "and no MathML twin")
	assert.NotContains(t, actual, "annotation")
}

// TestMathAltTextCarriesTheSource covers what makes a published formula
// findable: the image's alt text is the LaTeX it was written from, so search
// and screen readers still have something to work with.
func TestMathAltTextCarriesTheSource(t *testing.T) {
	actual, _, err := compileMath(t, `A matrix $\begin{pmatrix} a & b \end{pmatrix}$ here.`+"\n", "math")
	require.NoError(t, err)
	assertWellFormed(t, actual)

	// Escaped, because the formula is interpolated into an attribute and TeX is
	// made of the characters that would end one.
	assert.Contains(t, actual, `ac:alt="\begin{pmatrix} a &amp; b \end{pmatrix}"`)
}

// TestMathDisplayAndInlineAreDifferentImages covers TeX's own distinction
// surviving the trip: a display formula is set larger than the same formula
// inline, so the two cannot share one attachment.
func TestMathDisplayAndInlineAreDifferentImages(t *testing.T) {
	_, attachments, err := compileMath(t, "Inline $\\sum_{i=1}^{n} i$ and display:\n\n$$\\sum_{i=1}^{n} i$$\n", "math")
	require.NoError(t, err)

	require.Len(t, attachments, 2)
	assert.NotEqual(t, attachments[0].Filename, attachments[1].Filename)
}

// TestMathInlineImageIsNotAligned covers where Confluence puts the picture: a
// formula written in the run of a sentence carries no alignment, so it stays in
// that sentence, and a display formula is centred on a line of its own.
func TestMathInlineImageIsNotAligned(t *testing.T) {
	actual, _, err := compileMath(t, "Inline $x^2$ and display:\n\n$$y^2$$\n", "math")
	require.NoError(t, err)
	assertWellFormed(t, actual)

	assert.NotContains(t, actual, `ac:inline`)
	assert.Equal(t, 1, strings.Count(actual, `ac:align="center"`), "only the display formula is centred")
	assert.Regexp(t, `<ac:image ac:original-width="\d+" ac:original-height="\d+" ac:custom-width="true" ac:width="\d+" ac:height="\d+" ac:alt="x\^2">`, actual)
	assert.Contains(t, actual, `ac:alt="y^2">`)
}

// TestMathInlineInTableCellIsInAParagraph covers the table cell: Confluence
// sets an image inline only inside a paragraph, which its editor always puts in
// a cell and GFM does not. A cell without an inline formula is left as it was.
func TestMathInlineInTableCellIsInAParagraph(t *testing.T) {
	actual, _, err := compileMath(t, "| a | b |\n| --- | --- |\n| x $x^2$ y | plain |\n", "math")
	require.NoError(t, err)
	assertWellFormed(t, actual)

	assert.Regexp(t, `<td><p>x <ac:image [^>]*ac:alt="x\^2">.*?</ac:image> y</p>\s*</td>`, actual)
	assert.Contains(t, actual, "<td>plain</td>")
}

// TestMathRepeatedFormulaIsUploadedOnce covers the deduplication. A symbol
// repeated through a page is one image; uploading it once per occurrence would
// put dozens of identical attachments on the page.
func TestMathRepeatedFormulaIsUploadedOnce(t *testing.T) {
	actual, attachments, err := compileMath(t, "First $x^2$ and again $x^2$ and once more $x^2$.\n", "math")
	require.NoError(t, err)
	assertWellFormed(t, actual)

	require.Len(t, attachments, 1)
	assert.Equal(t, 3, strings.Count(actual, "<ac:image"), "but every occurrence still shows it")
}

// TestMathBrokenFormulaFailsTheRun covers a formula that is not valid TeX.
// MathJax renders its own complaint into the image rather than failing, so
// without the check a typo publishes a picture of the words "Missing close
// brace" in the middle of a sentence.
func TestMathBrokenFormulaFailsTheRun(t *testing.T) {
	_, _, err := compileMath(t, "A broken $\\frac{a$ formula.\n", "math")
	require.Error(t, err)

	assert.Contains(t, err.Error(), "Missing close brace")
}

// TestMathWithoutTheFeatureIsLeftAlone covers the default: with the feature
// off, a formula is text, and a document full of dollar signs is unaffected.
func TestMathWithoutTheFeatureIsLeftAlone(t *testing.T) {
	actual, attachments, err := compileMath(t, "An $E = mc^2$ formula.\n", "mermaid", "mention")
	require.NoError(t, err)

	assert.Contains(t, actual, "$E = mc^2$")
	assert.Empty(t, attachments)
}

// TestMathDoesNotEatPrices covers the parser rule that matters most in ordinary
// documents: a sentence about money is not mathematics.
func TestMathDoesNotEatPrices(t *testing.T) {
	actual, attachments, err := compileMath(t, "It costs $5 and $7 today.\n", "math")
	require.NoError(t, err)
	assertWellFormed(t, actual)

	assert.Contains(t, actual, "It costs $5 and $7 today.")
	assert.Empty(t, attachments)
}

// TestMathPNGFormat covers the default format end to end.
//
// PNG is what Confluence certainly displays, and rasterising costs the same
// browser mermaid already needs, so it is what a document gets unless it asks
// for the vector picture instead.
func TestMathPNGFormat(t *testing.T) {
	lib, err := stdlib.New(context.Background(), nil)
	require.NoError(t, err)

	actual, attachments, err := markdown.CompileMarkdown(t.Context(), []byte("An $E = mc^2$ formula.\n"), lib, "testdata/test.md",
		markdown.Options{Browser: markdown.TestBrowser, Features: []string{"math"}, MathScale: 2})
	require.NoError(t, err)
	assertWellFormed(t, actual)

	require.Len(t, attachments, 1)
	assert.True(t, strings.HasSuffix(attachments[0].Filename, ".png"))
	assert.Contains(t, actual, `<ri:attachment ri:filename="`+attachments[0].Filename+`"/>`)

	// The formula still occupies the space it asked for, whatever the format.
	assert.Contains(t, actual, `ac:original-width="70"`)
}

// TestMathRejectsAnUnknownFormat covers the value the flag will not take. The
// CLI rejects it up front; this is the second line of that check, for a caller
// that reaches CompileMarkdown directly.
func TestMathRejectsAnUnknownFormat(t *testing.T) {
	lib, err := stdlib.New(context.Background(), nil)
	require.NoError(t, err)

	_, _, err = markdown.CompileMarkdown(t.Context(), []byte("An $E = mc^2$ formula.\n"), lib, "testdata/test.md",
		markdown.Options{Features: []string{"math"}, MathOutput: "jpeg"})
	require.Error(t, err)

	assert.Contains(t, err.Error(), "jpeg")
}

// compileMathMacro compiles with formulas published as macros, for the app
// installed as "app-id/env-id", and with MkDocs admonitions on so that they can
// be covered. A formula the macros cannot carry is published as an SVG, which
// needs no browser.
func compileMathMacro(t *testing.T, source string) (string, []attachment.Attachment, error) {
	t.Helper()

	lib, err := stdlib.New(context.Background(), nil)
	require.NoError(t, err)

	return markdown.CompileMarkdown(t.Context(), []byte(source), lib, "testdata/test.md", markdown.Options{
		Features:     []string{"math", "mkdocsadmonitions"},
		MathOutput:   imageformat.SVG,
		MathMacroApp: "app-id/env-id",
	})
}

// TestMathMacroDisplayFormula covers what a display formula becomes with the
// macro format: the app's block macro, at block level and not inside a <p>,
// keyed by the installation it was given, and with nothing uploaded.
func TestMathMacroDisplayFormula(t *testing.T) {
	for name, source := range map[string]string{
		"one line": "$$x^2$$\n",
		"fenced":   "$$\nx^2\n$$\n",
		"brackets": "\\[x^2\\]\n",
	} {
		t.Run(name, func(t *testing.T) {
			actual, attachments, err := compileMathMacro(t, source)
			require.NoError(t, err)
			assertWellFormed(t, actual)

			assert.Empty(t, attachments)
			assert.True(t, strings.HasPrefix(actual, "<ac:adf-extension>"), actual)
			assert.NotContains(t, actual, "<p>")
			assert.Contains(t, actual, `<ac:adf-attribute key="extension-key">app-id/env-id/static/latex-math-block</ac:adf-attribute>`)
			assert.Contains(t, actual, `<ac:adf-parameter key="body">x^2</ac:adf-parameter>`)
		})
	}
}

// TestMathMacroBodyIsEscaped covers the one escape the body goes through: the
// formula is XML text, so an alignment "&" is an entity. Its backslashes are
// written as they are, which is what the app reads.
func TestMathMacroBodyIsEscaped(t *testing.T) {
	actual, _, err := compileMathMacro(t, "$$\n\\begin{pmatrix} a & b \\\\ c & d \\end{pmatrix}\n$$\n")
	require.NoError(t, err)
	assertWellFormed(t, actual)

	assert.Contains(t, actual, `<ac:adf-parameter key="body">\begin{pmatrix} a &amp; b \\ c &amp; d \end{pmatrix}</ac:adf-parameter>`)
}

// TestMathMacroLocalIDs covers the id Confluence tells two macros apart by: the
// same formula twice on a page is two macros, and the same page compiled twice
// is the same page.
func TestMathMacroLocalIDs(t *testing.T) {
	const source = "$$x^2$$\n\n$$x^2$$\n"
	ids := regexp.MustCompile(`<ac:adf-attribute key="local-id">([0-9a-f-]{36})</ac:adf-attribute>`)

	first, _, err := compileMathMacro(t, source)
	require.NoError(t, err)
	again, _, err := compileMathMacro(t, source)
	require.NoError(t, err)

	found := ids.FindAllStringSubmatch(first, -1)
	require.Len(t, found, 2)
	assert.NotEqual(t, found[0][1], found[1][1])
	assert.Equal(t, first, again)
}

// TestMathMacroInlineFormula covers what a formula in the run of a sentence
// becomes with the macro format: the app's inline macro, inside the paragraph,
// with nothing uploaded. "$$" in a sentence is an inline formula like any other.
func TestMathMacroInlineFormula(t *testing.T) {
	actual, attachments, err := compileMathMacro(t, "Since $a \\leq b$ and $$\\sum x$$ hold.\n")
	require.NoError(t, err)
	assertWellFormed(t, actual)

	assert.Empty(t, attachments)
	assert.True(t, strings.HasPrefix(actual, "<p>Since <ac:adf-extension><ac:adf-node type=\"inline-extension\">"), actual)
	assert.Contains(t, actual, `</ac:adf-extension> hold.</p>`)
	assert.Contains(t, actual, `<ac:adf-attribute key="extension-key">app-id/env-id/static/latex-math-inline</ac:adf-attribute>`)
	assert.Contains(t, actual, `<ac:adf-parameter key="body">a \leq b</ac:adf-parameter>`)
	assert.Contains(t, actual, `<ac:adf-parameter key="body">\sum x</ac:adf-parameter>`)
	assert.NotContains(t, actual, "latex-math-block")
}

// TestMathMacroInlineInContainers covers the containers the inline macro is
// published in besides a top-level paragraph: list items, tight and loose,
// quotes, nested ones too, the three spellings of an admonition, and table
// cells.
func TestMathMacroInlineInContainers(t *testing.T) {
	for name, source := range map[string]string{
		"tight list":     "- item $x^2$\n- other\n",
		"loose list":     "- item $x^2$\n\n- other\n",
		"ordered list":   "1. item $x^2$\n",
		"nested list":    "- outer\n  - inner $x^2$\n",
		"quote":          "> quoted $x^2$\n",
		"nested quote":   "> outer\n>\n> > inner $x^2$\n",
		"list in quote":  "> - item $x^2$\n",
		"github alert":   "> [!NOTE]\n> noted $x^2$\n",
		"legacy info":    "> **Info:** noted $x^2$\n",
		"quote in alert": "> [!NOTE]\n> noted\n>\n> > inner $x^2$\n",
		"mkdocs":         "!!! note\n    noted $x^2$\n",
		"table cell":     "| a | b |\n| - | - |\n| $x^2$ | text |\n",
		"table header":   "| $x^2$ | b |\n| - | - |\n| 1 | 2 |\n",
	} {
		t.Run(name, func(t *testing.T) {
			actual, attachments, err := compileMathMacro(t, source)
			require.NoError(t, err)
			assertWellFormed(t, actual)

			assert.Empty(t, attachments)
			assert.Contains(t, actual, `<ac:adf-node type="inline-extension">`)
			assert.Contains(t, actual, `<ac:adf-parameter key="body">x^2</ac:adf-parameter>`)
		})
	}
}

// TestMathMacroDisplayInContainers covers the containers the block macro is
// published in besides the top level: list items, quotes and admonitions,
// nested ones and a GitHub alert too, in both the fenced form and "$$x$$" on a
// line of its own.
func TestMathMacroDisplayInContainers(t *testing.T) {
	for name, source := range map[string]string{
		"loose list, one line":  "- item\n\n  $$x^2$$\n",
		"list, fenced":          "- item\n\n  $$\n  x^2\n  $$\n",
		"nested list, brackets": "- outer\n  - inner\n\n    \\[x^2\\]\n",
		"quote, fenced":         "> quoted\n>\n> $$\n> x^2\n> $$\n",
		"nested quote, fenced":  "> outer\n>\n> > $$\n> > x^2\n> > $$\n",
		"github alert, fenced":  "> [!NOTE]\n> noted\n>\n> $$\n> x^2\n> $$\n",
		"mkdocs, fenced":        "!!! note\n    $$\n    x^2\n    $$\n",
		"mkdocs, one line":      "!!! note\n    noted\n\n    $$x^2$$\n",
	} {
		t.Run(name, func(t *testing.T) {
			actual, attachments, err := compileMathMacro(t, source)
			require.NoError(t, err)
			assertWellFormed(t, actual)

			assert.Empty(t, attachments)
			assert.Contains(t, actual, `<ac:adf-node type="extension">`)
			assert.Contains(t, actual, `<ac:adf-parameter key="body">x^2</ac:adf-parameter>`)
			assert.NotRegexp(t, `<p>\s*<ac:adf-extension>`, actual)
		})
	}
}

// TestMathMacroLeavesOtherFormulasAsPictures covers what the macros cannot
// carry, which is published as the SVG picture instead: a formula inside
// emphasis or a link, which ADF puts no mark on for an extension, and one in a
// heading.
func TestMathMacroLeavesOtherFormulasAsPictures(t *testing.T) {
	for name, source := range map[string]string{
		"emphasis": "Stressed *$x^2$* here.\n",
		"link":     "See [$x^2$](https://example.com).\n",
		"heading":  "# Cost $x^2$\n",
	} {
		t.Run(name, func(t *testing.T) {
			actual, attachments, err := compileMathMacro(t, source)
			require.NoError(t, err)
			assertWellFormed(t, actual)

			assert.NotContains(t, actual, "ac:adf-extension")
			require.Len(t, attachments, 1)
			assert.True(t, strings.HasSuffix(attachments[0].Filename, ".svg"), attachments[0].Filename)
		})
	}
}

// TestMathMacroStillFailsABrokenFormula covers the check the picture gave for
// free: the app would show its complaint on the page, so the formula is still
// typeset once here to fail the run instead.
func TestMathMacroStillFailsABrokenFormula(t *testing.T) {
	_, _, err := compileMathMacro(t, "$$\\frac{a$$\n")
	require.Error(t, err)

	assert.Contains(t, err.Error(), "Missing close brace")
}

// TestMathMacroRefusesAnInvalidApp covers a caller reaching CompileMarkdown
// with a name that is not "<app-id>/<environment-id>", which would key the
// macro by an app that does not exist.
func TestMathMacroRefusesAnInvalidApp(t *testing.T) {
	lib, err := stdlib.New(context.Background(), nil)
	require.NoError(t, err)

	_, _, err = markdown.CompileMarkdown(t.Context(), []byte("$$x^2$$\n"), lib, "testdata/test.md",
		markdown.Options{Features: []string{"math"}, MathOutput: imageformat.SVG, MathMacroApp: "app-id"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "<app-id>/<environment-id>")
}

// TestMathWithoutAMacroAppIsPublishedAsPictures covers the default: formulas
// are images unless an app is named.
func TestMathWithoutAMacroAppIsPublishedAsPictures(t *testing.T) {
	actual, attachments, err := compileMath(t, "$$x^2$$\n", "math")
	require.NoError(t, err)

	assert.NotContains(t, actual, "ac:adf-extension")
	assert.Len(t, attachments, 1)
}
