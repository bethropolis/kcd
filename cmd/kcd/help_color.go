package main

import (
	"bytes"
	"io"
	"os"
	"strings"

	"github.com/bethropolis/kcd/internal/termcolor"
	"github.com/urfave/cli/v3"
)

// installColorHelp wraps the default help printer so help structure is
// colored when the writer's stream allows color. The palette comes from
// the writer urfave hands the printer (stdout normally, stderr for usage
// errors), never from os.Stdout unconditionally. EXAMPLES from the
// registry are appended for known command paths, colored or not.
func installColorHelp() {
	def := cli.HelpPrinter
	cli.HelpPrinter = func(w io.Writer, templ string, data any) {
		var palette termcolor.Palette
		if f, ok := w.(*os.File); ok {
			palette = termcolor.For(f)
		}
		var buf bytes.Buffer
		def(&buf, templ, data)
		text := buf.String()
		if cmd, ok := data.(*cli.Command); ok {
			if examples := renderExamples(cmd.FullName()); examples != "" {
				if !strings.HasSuffix(text, "\n") {
					text += "\n"
				}
				text += "\n" + examples
			}
		}
		if palette.Enabled() {
			text = colorizeHelp(text, palette)
		}
		_, _ = io.WriteString(w, text)
	}
}

// colorizeHelp applies the help palette to already-rendered help text:
// section headers bold yellow, the command path bold in NAME/USAGE,
// command and flag names cyan, placeholders yellow, annotations and
// example comments dim. Descriptions and copyable values stay plain, so
// stripping ANSI yields the input exactly.
func colorizeHelp(text string, palette termcolor.Palette) string {
	if !palette.Enabled() {
		return text
	}
	lines := strings.Split(text, "\n")
	section := ""
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if isHelpSectionHeader(trimmed) {
			section = trimmed
			lines[i] = palette.Paint(termcolor.StyleBold|termcolor.StyleYellow, trimmed)
			continue
		}
		switch {
		case section == "NAME:" || section == "USAGE:":
			lines[i] = paintUsageLine(line, palette)
		case section == "COMMANDS:":
			lines[i] = paintCommandLine(line, palette)
		case section == "EXAMPLES:":
			lines[i] = paintExampleLine(line, palette)
		case strings.HasSuffix(section, "OPTIONS:"):
			lines[i] = paintOptionLine(line, palette)
		}
	}
	return strings.Join(lines, "\n")
}

func isHelpSectionHeader(trimmed string) bool {
	if len(trimmed) < 2 || !strings.HasSuffix(trimmed, ":") {
		return false
	}
	for _, r := range trimmed {
		if (r < 'A' || r > 'Z') && r != ' ' && r != '-' && r != '/' && r != '&' && r != ':' {
			return false
		}
	}
	return true
}

// paintUsageLine bolds the leading command-path words and yellows any
// bracketed placeholders that follow.
func paintUsageLine(line string, palette termcolor.Palette) string {
	indent, rest := splitIndent(line)
	pathEnd := 0
	for pathEnd < len(rest) {
		word, width := nextWord(rest[pathEnd:])
		if !isPathWord(word) {
			break
		}
		pathEnd += width
		for pathEnd < len(rest) && rest[pathEnd] == ' ' {
			pathEnd++
		}
	}
	if pathEnd == 0 {
		return line
	}
	// Trim the trailing separator spaces back out of the bold span.
	boldEnd := pathEnd
	for boldEnd > 0 && rest[boldEnd-1] == ' ' {
		boldEnd--
	}
	return indent + palette.Paint(termcolor.StyleBold, rest[:boldEnd]) + paintBrackets(rest[boldEnd:], palette)
}

// paintCommandLine colors the command name and any ", alias" cyan.
func paintCommandLine(line string, palette termcolor.Palette) string {
	indent, rest := splitIndent(line)
	cyan := func(s string) string { return palette.Paint(termcolor.StyleCyan, s) }
	end := strings.IndexByte(rest, ' ')
	if end < 0 {
		return indent + cyan(rest)
	}
	head, tail := rest[:end], rest[end:]
	if !strings.HasSuffix(head, ",") {
		return indent + cyan(head) + tail
	}
	gap := len(tail) - len(strings.TrimLeft(tail, " "))
	alias, after := splitFirstWord(tail[gap:])
	return indent + cyan(head) + tail[:gap] + cyan(alias) + after
}

// paintOptionLine colors leading flag tokens cyan (value-type words such
// as "string" stay plain) and dims trailing annotations in the description.
func paintOptionLine(line string, palette termcolor.Palette) string {
	indent, rest := splitIndent(line)
	if !strings.HasPrefix(rest, "-") {
		return line
	}
	specEnd := strings.Index(rest, "  ")
	if specEnd < 0 {
		specEnd = len(rest)
	}
	spec, tail := rest[:specEnd], rest[specEnd:]
	spec = paintTokens(spec, func(token string) bool {
		return strings.HasPrefix(token, "-")
	}, palette, termcolor.StyleCyan)
	return indent + spec + dimAnnotations(tail, palette)
}

// paintExampleLine dims comment lines and colors example commands:
// leading path words and flags cyan, <...> and [...] placeholders yellow,
// everything else (values, quoted text) plain.
func paintExampleLine(line string, palette termcolor.Palette) string {
	indent, rest := splitIndent(line)
	if strings.HasPrefix(rest, "#") {
		return indent + palette.Paint(termcolor.StyleDim, rest)
	}
	var b strings.Builder
	b.WriteString(indent)
	inPath := true
	for i := 0; i < len(rest); {
		if rest[i] == ' ' {
			b.WriteByte(' ')
			i++
			continue
		}
		if rest[i] == '[' || rest[i] == '<' {
			end := bracketSpanEnd(rest[i:])
			if end > 0 {
				b.WriteString(palette.Paint(termcolor.StyleYellow, rest[i:i+end]))
				i += end
				inPath = false
				continue
			}
		}
		word, width := nextWord(rest[i:])
		switch {
		case inPath && isPathWord(word):
			b.WriteString(palette.Paint(termcolor.StyleCyan, word))
		case strings.HasPrefix(word, "-"):
			inPath = false
			b.WriteString(palette.Paint(termcolor.StyleCyan, word))
		default:
			inPath = false
			b.WriteString(word)
		}
		i += width
	}
	return b.String()
}

// paintBrackets yellows <...> and [...] spans (nesting-aware for []).
func paintBrackets(s string, palette termcolor.Palette) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '[' || s[i] == '<' {
			if end := bracketSpanEnd(s[i:]); end > 0 {
				b.WriteString(palette.Paint(termcolor.StyleYellow, s[i:i+end]))
				i += end
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// bracketSpanEnd returns the length of the bracketed span starting at
// s[0], or 0 if unterminated. Square brackets nest; angle brackets end
// at the first closing bracket.
func bracketSpanEnd(s string) int {
	if len(s) == 0 {
		return 0
	}
	switch s[0] {
	case '<':
		if j := strings.IndexByte(s, '>'); j >= 0 {
			return j + 1
		}
	case '[':
		depth := 0
		for j := 0; j < len(s); j++ {
			switch s[j] {
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					return j + 1
				}
			}
		}
	}
	return 0
}

func isPathWord(word string) bool {
	if word == "" {
		return false
	}
	for i, r := range word {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		if i == 0 {
			if !isLetter {
				return false
			}
		} else if !isLetter && !isDigit && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// nextWord returns the next space-delimited word and its width, not
// including trailing spaces: callers must not skip spaces they have not
// written (paintExampleLine re-emits them; paintUsageLine skips them
// itself when slicing the original line).
func nextWord(s string) (string, int) {
	i := strings.IndexByte(s, ' ')
	if i < 0 {
		return s, len(s)
	}
	return s[:i], i
}

// dimAnnotations dims [$VAR], (default: ...) and (required) annotations.
// Other parentheticals in descriptions are not annotations and stay plain.
func dimAnnotations(s string, palette termcolor.Palette) string {
	offset := 0
	for offset < len(s) {
		start, end := findAnnotation(s[offset:])
		if start < 0 {
			return s
		}
		start += offset
		end += offset
		painted := palette.Paint(termcolor.StyleDim, s[start:end])
		s = s[:start] + painted + s[end:]
		offset = start + len(painted)
	}
	return s
}

// findAnnotation returns the [start,end) span of the next annotation in s,
// or (-1,-1). Annotations are [$VAR], (default: ...) and (required).
func findAnnotation(s string) (int, int) {
	bestStart, bestEnd := -1, -1
	for _, c := range []struct{ start, end int }{
		findBracketAnnotation(s),
		findParenAnnotation(s, "(default:"),
		findParenAnnotation(s, "(required)"),
	} {
		if c.start >= 0 && (bestStart < 0 || c.start < bestStart) {
			bestStart, bestEnd = c.start, c.end
		}
	}
	return bestStart, bestEnd
}

func findBracketAnnotation(s string) struct{ start, end int } {
	i := strings.Index(s, "[$")
	if i < 0 {
		return struct{ start, end int }{-1, -1}
	}
	j := strings.IndexByte(s[i:], ']')
	if j < 0 {
		return struct{ start, end int }{-1, -1}
	}
	return struct{ start, end int }{i, i + j + 1}
}

func findParenAnnotation(s, prefix string) struct{ start, end int } {
	i := strings.Index(s, prefix)
	if i < 0 {
		return struct{ start, end int }{-1, -1}
	}
	depth := 0
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return struct{ start, end int }{i, j + 1}
			}
		}
	}
	return struct{ start, end int }{-1, -1}
}

func splitIndent(line string) (indent, rest string) {
	trimmed := strings.TrimLeft(line, " ")
	return line[:len(line)-len(trimmed)], trimmed
}

func splitFirstWord(s string) (word, rest string) {
	if i := strings.IndexByte(s, ' '); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

// paintTokens paints space-separated tokens matching shouldPaint with
// style, preserving the original separators.
func paintTokens(s string, shouldPaint func(string) bool, palette termcolor.Palette, style termcolor.Style) string {
	var b strings.Builder
	for len(s) > 0 {
		if s[0] == ' ' {
			b.WriteByte(' ')
			s = s[1:]
			continue
		}
		word, rest := splitFirstWord(s)
		if shouldPaint(word) {
			b.WriteString(palette.Paint(style, word))
		} else {
			b.WriteString(word)
		}
		s = rest
	}
	return b.String()
}
