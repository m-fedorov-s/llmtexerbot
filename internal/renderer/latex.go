package renderer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const latexTemplate = `\documentclass[preview,border=5pt,width=8cm]{standalone}
\usepackage[paperwidth=10cm, paperheight=50cm]{geometry}
\usepackage[utf8]{inputenc}
\usepackage[T2A]{fontenc}
\usepackage[russian]{babel}
\usepackage{amsmath}
\usepackage{amssymb}
\usepackage{amsfonts}
\usepackage{enumitem}
\usepackage{tikz}
\frenchspacing
\begin{document}
%s
\end{document}
`

// Renderer converts LaTeX strings into PNG images using pdflatex + convert (ImageMagick).
type Renderer struct {
	timeout time.Duration
}

// New creates a new Renderer with the given compilation timeout.
func New(timeout time.Duration) *Renderer {
	return &Renderer{timeout: timeout}
}

// dangerousCommands is the denylist of LaTeX control words whose execution
// could cause file I/O, shell execution, macro redefinition, category-code
// manipulation, or other unsafe side-effects. Matching is case-insensitive.
//
// \begin and \end are intentionally NOT in this list so that environments
// such as enumerate, itemize, align, etc. continue to work.
//
// \endcsname and \repeat are intentionally NOT in this list: they are
// terminators/closers that are harmless on their own.
var dangerousCommands = map[string]bool{
	// File I/O and shell execution
	"input":       true,
	"include":     true,
	"includeonly": true,
	"openin":      true,
	"openout":     true,
	"read":        true,
	"write":       true,
	// Package / class loading
	"usepackage":     true,
	"requirepackage": true,
	"documentclass":  true,
	"loadclass":      true,
	// Macro definition primitives
	"def":              true,
	"edef":             true,
	"gdef":             true,
	"xdef":             true,
	"let":              true,
	"futurelet":        true,
	"newcommand":       true,
	"renewcommand":     true,
	"providecommand":   true,
	"newenvironment":   true,
	"renewenvironment": true,
	"newtheorem":       true,
	"newcounter":       true,
	// Low-level TeX expansion and name construction
	"csname":      true,
	"expandafter": true,
	"noexpand":    true,
	// Category-code and character-code manipulation
	"catcode":   true,
	"mathcode":  true,
	"lccode":    true,
	"uccode":    true,
	"sfcode":    true,
	"delcode":   true,
	"lowercase": true,
	"uppercase": true,
	// Every-token hooks
	"everyjob":     true,
	"everypar":     true,
	"everymath":    true,
	"everydisplay": true,
	"everyhbox":    true,
	"everyvbox":    true,
	"everycr":      true,
	"everyeof":     true,
	// Loop primitive (the \repeat terminator is safe on its own)
	"loop": true,
	// Diagnostic / output primitives
	"message":    true,
	"errmessage": true,
	"special":    true,
	"shipout":    true,
	// PDF primitives
	"pdfobj":        true,
	"pdfliteral":    true,
	"pdfximage":     true,
	"pdfrefximage":  true,
	"pdflastximage": true,
	"pdfcatalog":    true,
	"pdfinfo":       true,
	"pdfnames":      true,
	"pdffontattr":   true,
	"pdfstartlink":  true,
	"pdfendlink":    true,
	"pdfoutline":    true,
	"pdfannot":      true,
	// Immediate modifier
	"immediate": true,
	// Introspection / tracing
	"meaning":     true,
	"show":        true,
	"showthe":     true,
	"showbox":     true,
	"tracingall":  true,
	"inputlineno": true,
	"jobname":     true,
	"closeout":    true,
}

// sanitizeLatex sanitizes untrusted user input for safe insertion into
// latexTemplate. It uses a denylist strategy: all LaTeX control sequences are
// passed through verbatim unless they appear in dangerousCommands, in which
// case they are silently dropped together with any immediately following
// brace-delimited or bracket-delimited argument.
//
// Plain text (non-command characters) is passed through unchanged so that
// math operators, punctuation, and Unicode text all render correctly.
//
// Security model:
//   - Dangerous commands (file I/O, shell exec, macro defs, catcode changes,
//     PDF primitives) are stripped entirely.
//   - Safe math and text commands (\frac, \sqrt, \alpha, \begin, \end, …)
//     are preserved so legitimate LaTeX still compiles.
//   - No escaping of TeX specials is performed because they are required for
//     mathematical formulas (e.g. $, {, }, ^, _).
func sanitizeLatex(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}

	var out strings.Builder
	out.Grow(len(s))

	runes := []rune(s)
	i := 0
	for i < len(runes) {
		ch := runes[i]

		if ch != '\\' {
			out.WriteRune(ch)
			i++
			continue
		}

		// ch == '\\'
		if i+1 >= len(runes) {
			// Trailing backslash – emit as-is.
			out.WriteRune('\\')
			i++
			continue
		}

		next := runes[i+1]

		if !unicode.IsLetter(next) {
			// Control symbol (\\, \,, \;, \[, \], etc.) – always safe, emit as-is.
			out.WriteRune('\\')
			out.WriteRune(next)
			i += 2
			continue
		}

		// Control word: collect all consecutive letters after the backslash.
		j := i + 1
		for j < len(runes) && unicode.IsLetter(runes[j]) {
			j++
		}
		word := string(runes[i+1 : j])

		// Also consume any immediately trailing digits that are part of the
		// command token (e.g. \write18, \openout15, \read0, \closeout15).
		// We track the end of the "word+digits" span separately so that the
		// denylist lookup still uses only the letter portion.
		jd := j
		for jd < len(runes) && unicode.IsDigit(runes[jd]) {
			jd++
		}

		if dangerousCommands[strings.ToLower(word)] {
			// Drop the command (including any trailing digits).
			// Then consume ALL immediately following { } and [ ] argument
			// groups (with proper nesting) to avoid leaving orphaned
			// delimiters in the output.
			k := jd
			for {
				// Skip optional whitespace between command/arg and next arg.
				ws := k
				for ws < len(runes) && (runes[ws] == ' ' || runes[ws] == '\t') {
					ws++
				}
				if ws >= len(runes) || (runes[ws] != '{' && runes[ws] != '[') {
					break
				}
				opener := runes[ws]
				closer := map[rune]rune{'{': '}', '[': ']'}[opener]
				depth := 1
				k = ws + 1 // skip opener
				for k < len(runes) && depth > 0 {
					if runes[k] == opener {
						depth++
					} else if runes[k] == closer {
						depth--
					}
					k++
				}
			}
			i = k
			continue
		}

		// Safe command: emit backslash + word (without the trailing digits,
		// which will be emitted as plain text in the next iteration).
		out.WriteRune('\\')
		out.WriteString(word)
		i = j
	}

	return out.String()
}

// Render takes a LaTeX formula string and returns PNG image bytes.
// It creates a temporary directory, writes a .tex file, runs pdflatex,
// converts the resulting PDF to PNG, reads the PNG, and cleans up.
func (r *Renderer) Render(latex string) ([]byte, error) {
	// Strip any outer math delimiters the LLM may have included to avoid
	// nesting them inside the $$ ... $$ already present in the template.
	latex = sanitizeLatex(latex)

	if latex == "" {
		return nil, fmt.Errorf("No latex code extracted")
	}

	// Create a scoped temporary directory for all intermediate files.
	tmpDir, err := os.MkdirTemp("", "latexrender-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// Write the .tex file.
	texPath := filepath.Join(tmpDir, "formula.tex")
	texContent := fmt.Sprintf(latexTemplate, latex)
	if err := os.WriteFile(texPath, []byte(texContent), 0600); err != nil {
		return nil, fmt.Errorf("write tex file: %w", err)
	}

	// Run pdflatex with a timeout context.
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()

	pdflatex := exec.CommandContext(ctx,
		"pdflatex",
		"-interaction=nonstopmode",
		"-halt-on-error",
		"-output-directory="+tmpDir,
		texPath,
	)
	pdflatex.Dir = tmpDir

	if out, err := pdflatex.CombinedOutput(); err != nil {
		// Include the last few lines of pdflatex output for diagnostics.
		snippet := lastLines(string(out), 20)
		return nil, fmt.Errorf("pdflatex failed: %w\n--- pdflatex output ---\n%s", err, snippet)
	}

	pdfPath := filepath.Join(tmpDir, "formula.pdf")
	pngPath := filepath.Join(tmpDir, "formula.png")

	// Convert PDF → PNG using ImageMagick's convert.
	// -density 300 gives high-resolution output; -trim removes whitespace.
	convertCtx, convertCancel := context.WithTimeout(context.Background(), r.timeout)
	defer convertCancel()

	convert := exec.CommandContext(convertCtx,
		"convert",
		"-density", "300",
		"-trim",
		"+repage",
		"-background", "white",
		"-bordercolor", "white",
		"-border", "20x20",
		"-alpha", "remove",
		pdfPath,
		pngPath,
	)

	if out, err := convert.CombinedOutput(); err != nil {
		// Fall back to dvipng if convert fails.
		dviPath := filepath.Join(tmpDir, "formula.dvi")
		if _, statErr := os.Stat(dviPath); statErr == nil {
			return r.renderWithDvipng(tmpDir, dviPath, pngPath)
		}
		snippet := lastLines(string(out), 10)
		return nil, fmt.Errorf("convert (ImageMagick) failed: %w\n--- convert output ---\n%s", err, snippet)
	}

	// Read the PNG bytes.
	pngBytes, err := os.ReadFile(pngPath)
	if err != nil {
		return nil, fmt.Errorf("read png file: %w", err)
	}

	return pngBytes, nil
}

// renderWithDvipng is a fallback that uses dvipng to convert a DVI file to PNG.
func (r *Renderer) renderWithDvipng(tmpDir, dviPath, pngPath string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()

	dvipng := exec.CommandContext(ctx,
		"dvipng",
		"-D", "300",
		"-T", "tight",
		"-bg", "White",
		"-o", pngPath,
		dviPath,
	)
	dvipng.Dir = tmpDir

	if out, err := dvipng.CombinedOutput(); err != nil {
		snippet := lastLines(string(out), 10)
		return nil, fmt.Errorf("dvipng failed: %w\n--- dvipng output ---\n%s", err, snippet)
	}

	pngBytes, err := os.ReadFile(pngPath)
	if err != nil {
		return nil, fmt.Errorf("read png file (dvipng): %w", err)
	}

	return pngBytes, nil
}

// lastLines returns the last n lines of s, joined by newlines.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[len(lines)-n:], "\n")
}
