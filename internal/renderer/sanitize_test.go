package renderer

import (
	"testing"
)

func TestSanitizeLatex(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		// ── Passthrough: safe math and text ──────────────────────────────────
		{
			name:  "plain text unchanged",
			input: "Hello\n\nworld",
			want:  "Hello\n\nworld",
		},
		{
			name:  "math formula unchanged",
			input: `$\dfrac{(2^3)\cdot(\sqrt{4})}{(6^2)^5}$`,
			want:  `$\dfrac{(2^3)\cdot(\sqrt{4})}{(6^2)^5}$`,
		},
		{
			name:  "cyrillic plain text unchanged",
			input: `вычислите $\dfrac{(2^3)\cdot(\sqrt{4})}{(6^2)^5}$`,
			want:  `вычислите $\dfrac{(2^3)\cdot(\sqrt{4})}{(6^2)^5}$`,
		},
		{
			name:  "safe math commands preserved",
			input: `\frac{1}{2} + \sqrt{x} + \alpha`,
			want:  `\frac{1}{2} + \sqrt{x} + \alpha`,
		},
		{
			name:  "begin and end environments preserved",
			input: `\begin{enumerate}\item a\end{enumerate}`,
			want:  `\begin{enumerate}\item a\end{enumerate}`,
		},
		{
			name:  "align environment preserved",
			input: `\begin{align} x &= 1 \\ y &= 2 \end{align}`,
			want:  `\begin{align} x &= 1 \\ y &= 2 \end{align}`,
		},
		{
			name:  "control symbols preserved",
			input: `a \\ b`,
			want:  `a \\ b`,
		},
		{
			name:  "math specials preserved",
			input: `x^2 + y_1 = z & w`,
			want:  `x^2 + y_1 = z & w`,
		},
		{
			name:  "dollar signs preserved",
			input: `$x + y$`,
			want:  `$x + y$`,
		},
		{
			name:  "braces preserved in math",
			input: `\frac{a}{b}`,
			want:  `\frac{a}{b}`,
		},
		{
			name:  "UTF-8 multibyte runes preserved",
			input: "Привет 漢字 مرحبا",
			want:  "Привет 漢字 مرحبا",
		},
		{
			name:  "trailing backslash emitted as-is",
			input: `x\`,
			want:  `x\`,
		},
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "whitespace-only trimmed to empty",
			input: "   \t\n  ",
			want:  "",
		},
		{
			// Use a raw string literal so \f is a backslash+f, not a form-feed.
			name:  "leading and trailing whitespace trimmed",
			input: `  \frac{1}{2}  `,
			want:  `\frac{1}{2}`,
		},
		{
			name:  "endcsname preserved (safe terminator)",
			input: `\endcsname`,
			want:  `\endcsname`,
		},
		{
			name:  "repeat preserved (safe loop terminator)",
			input: `\repeat`,
			want:  `\repeat`,
		},

		// ── Dangerous commands stripped ───────────────────────────────────────
		{
			name:  `\input stripped with argument`,
			input: `\input{/etc/passwd}`,
			want:  ``,
		},
		{
			name:  `\include stripped with argument`,
			input: `\include{secret}`,
			want:  ``,
		},
		{
			name:  `\includeonly stripped`,
			input: `\includeonly{chapter1}`,
			want:  ``,
		},
		{
			// \write18 – the control word is "write", trailing "18" are digits
			// consumed as part of the token; the {…} argument is also consumed.
			name:  `\write18 stripped with argument`,
			input: `\write18{rm -rf /}`,
			want:  ``,
		},
		{
			// \write{16}{hello} – two consecutive brace groups both consumed.
			name:  `\write stripped with two arguments`,
			input: `\write{16}{hello}`,
			want:  ``,
		},
		{
			// \read0 – digits consumed, no brace arg; " to \line" is plain text.
			name:  `\read stripped with digit`,
			input: `\read0 to \line`,
			want:  ` to \line`,
		},
		{
			// \openout15={…} – digits consumed, then "=" is plain text, then {…}.
			// The "=" is NOT a brace/bracket so argument consumption stops there.
			name:  `\openout stripped with digit`,
			input: `\openout15={/tmp/evil.tex}`,
			want:  `={/tmp/evil.tex}`,
		},
		{
			name:  `\openin stripped with digit`,
			input: `\openin5={/etc/hosts}`,
			want:  `={/etc/hosts}`,
		},
		{
			name:  `\closeout stripped with digit`,
			input: `\closeout15`,
			want:  ``,
		},
		{
			name:  `\usepackage stripped with argument`,
			input: `\usepackage{shellesc}`,
			want:  ``,
		},
		{
			// \usepackage[utf8]{inputenc} – bracket arg then brace arg both consumed.
			name:  `\usepackage stripped with bracket and brace arguments`,
			input: `\usepackage[utf8]{inputenc}`,
			want:  ``,
		},
		{
			name:  `\documentclass stripped`,
			input: `\documentclass{article}`,
			want:  ``,
		},
		{
			// \def\evil{…} – \def is stripped; no brace/bracket immediately follows
			// (next token is \evil), so \evil and its argument remain.
			name:  `\def stripped, following tokens preserved`,
			input: `\def\evil{rm -rf /}`,
			want:  `\evil{rm -rf /}`,
		},
		{
			name:  `\edef stripped`,
			input: `\edef\x{bad}`,
			want:  `\x{bad}`,
		},
		{
			name:  `\gdef stripped`,
			input: `\gdef\foo{bar}`,
			want:  `\foo{bar}`,
		},
		{
			name:  `\let stripped`,
			input: `\let\relax=\undefined`,
			want:  `\relax=\undefined`,
		},
		{
			// \newcommand{\evil}[1]{#1} – first arg {\evil} consumed, then [1],
			// then {#1}: all three groups consumed.
			name:  `\newcommand stripped with all arguments`,
			input: `\newcommand{\evil}[1]{#1}`,
			want:  ``,
		},
		{
			name:  `\renewcommand stripped with all arguments`,
			input: `\renewcommand{\textbf}[1]{#1}`,
			want:  ``,
		},
		{
			// \csname is stripped (no brace/bracket follows); the space and
			// "input" are plain text; \endcsname is NOT in the denylist so it
			// passes through. The space after \csname is preserved as-is.
			name:  `\csname stripped, endcsname preserved`,
			input: `\csname input\endcsname`,
			want:  ` input\endcsname`,
		},
		{
			// \catcode is stripped (no brace/bracket follows); the backtick is
			// a plain character (not a backslash), so it is emitted as-is.
			// Input: \catcode`@=11  (backtick is a literal rune, not \`)
			name:  `\catcode stripped, following characters preserved`,
			input: "\\catcode`@=11",
			want:  "`@=11",
		},
		{
			name:  `\special stripped with argument`,
			input: `\special{ps: exec}`,
			want:  ``,
		},
		{
			// \shipout has no brace/bracket immediately after it; \hbox passes through.
			name:  `\shipout stripped, following command preserved`,
			input: `\shipout\hbox{x}`,
			want:  `\hbox{x}`,
		},
		{
			// \immediate is stripped (no brace/bracket follows); \write is then
			// the next token, also stripped; "18{id}" – digits consumed, {id} consumed.
			name:  `\immediate and \write18 both stripped`,
			input: `\immediate\write18{id}`,
			want:  ``,
		},
		{
			name:  `\pdfliteral stripped with argument`,
			input: `\pdfliteral{/Subtype /Type1}`,
			want:  ``,
		},
		{
			// \loop is stripped (no brace/bracket follows); \repeat is NOT in
			// the denylist so it passes through.
			name:  `\loop stripped, \repeat preserved`,
			input: `\loop\repeat`,
			want:  `\repeat`,
		},
		{
			name:  `\message stripped with argument`,
			input: `\message{secret}`,
			want:  ``,
		},
		{
			name:  `\errmessage stripped with argument`,
			input: `\errmessage{oops}`,
			want:  ``,
		},
		{
			// \show has no brace/bracket; \frac passes through.
			name:  `\show stripped, following command preserved`,
			input: `\show\frac`,
			want:  `\frac`,
		},
		{
			name:  `\jobname stripped`,
			input: `\jobname`,
			want:  ``,
		},
		{
			name:  `case-insensitive denylist: \INPUT stripped`,
			input: `\INPUT{/etc/passwd}`,
			want:  ``,
		},
		{
			// \Write18 – word is "Write", digits "18" consumed, {id} consumed.
			name:  `case-insensitive denylist: \Write18 stripped`,
			input: `\Write18{id}`,
			want:  ``,
		},

		// ── Dangerous command embedded in safe content ────────────────────────
		{
			name:  "dangerous command in middle of formula",
			input: `\frac{1}{2}\input{evil}\sqrt{x}`,
			want:  `\frac{1}{2}\sqrt{x}`,
		},
		{
			name:  "multiple dangerous commands stripped",
			input: `\input{a}\include{b}\write18{c}`,
			want:  ``,
		},

		// ── Determinism ───────────────────────────────────────────────────────
		{
			name:  "deterministic: same input same output",
			input: `\frac{1}{2}`,
			want:  `\frac{1}{2}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeLatex(tc.input)
			if got != tc.want {
				t.Errorf("sanitizeLatex(%q)\n  got  %q\n  want %q", tc.input, got, tc.want)
			}
		})
	}
}

// TestSanitizeLatexDeterminism verifies that repeated calls with the same
// input always produce identical output.
func TestSanitizeLatexDeterminism(t *testing.T) {
	inputs := []string{
		`\frac{1}{2} + \sqrt{x}`,
		`\input{/etc/passwd}`,
		`вычислите $\dfrac{(2^3)\cdot(\sqrt{4})}{(6^2)^5}$`,
		`\begin{align} x &= 1 \end{align}`,
	}
	for _, in := range inputs {
		first := sanitizeLatex(in)
		for j := 0; j < 10; j++ {
			if got := sanitizeLatex(in); got != first {
				t.Errorf("non-deterministic output for %q: run 0 = %q, run %d = %q", in, first, j+1, got)
			}
		}
	}
}
