package renderer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const latexTemplate = `\documentclass[preview,border=2pt]{standalone}
\usepackage{amsmath}
\usepackage{amssymb}
\usepackage{amsfonts}
\begin{document}
$$ %s $$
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

// stripMathDelimiters removes any outer math delimiters from a LaTeX formula
// string that an LLM may have included (e.g. $$ ... $$, \[ ... \], $ ... $).
// Stripping prevents nested delimiters when the formula is inserted into the
// template, which already wraps the content in $$ ... $$.
func stripMathDelimiters(s string) string {
	s = strings.TrimSpace(s)

	// Remove surrounding $$ ... $$ (display math).
	if strings.HasPrefix(s, "$$") && strings.HasSuffix(s, "$$") && len(s) > 4 {
		s = strings.TrimSpace(s[2 : len(s)-2])
		return s
	}

	// Remove surrounding \[ ... \] (display math).
	if strings.HasPrefix(s, `\[`) && strings.HasSuffix(s, `\]`) && len(s) > 4 {
		s = strings.TrimSpace(s[2 : len(s)-2])
		return s
	}

	// Remove surrounding $ ... $ (inline math).
	if strings.HasPrefix(s, "$") && strings.HasSuffix(s, "$") && len(s) > 2 {
		s = strings.TrimSpace(s[1 : len(s)-1])
		return s
	}

	return s
}

// Render takes a LaTeX formula string and returns PNG image bytes.
// It creates a temporary directory, writes a .tex file, runs pdflatex,
// converts the resulting PDF to PNG, reads the PNG, and cleans up.
func (r *Renderer) Render(latex string) ([]byte, error) {
	// Strip any outer math delimiters the LLM may have included to avoid
	// nesting them inside the $$ ... $$ already present in the template.
	latex = stripMathDelimiters(latex)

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
