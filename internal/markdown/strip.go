package markdown

import (
	"regexp"
	"strings"
	"sync"
)

type rule struct {
	pattern     *regexp.Regexp
	replacement string
}

var fencedCode = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile("(?s)```[\\s\\S]*?```") })

// Compile only for Markdown inputs. Block rules run before inline syntax.
var rules = sync.OnceValue(func() []rule {
	compile := regexp.MustCompile
	return []rule{
		{fencedCode(), ""},
		{compile(`</?[a-zA-Z][^>]*>`), ""},
		{compile(`!\[[^\]]*\]\([^)]+\)`), ""},
		{compile(`\[([^\]]+)\]\([^)]+\)`), "$1"},
		{compile(`(?i)\bhttps?://\S+`), ""},
		{compile(`(?m)^#{1,6}\s+`), ""},
		{compile(`\*{3}(.+?)\*{3}`), "$1"},
		{compile(`\*{2}(.+?)\*{2}`), "$1"},
		{compile(`\*(.+?)\*`), "$1"},
		{compile(`(?:^|\s)_{3}(.+?)_{3}(?:\s|$)`), " $1 "},
		{compile(`(?:^|\s)_{2}(.+?)_{2}(?:\s|$)`), " $1 "},
		{compile(`(?:^|\s)_([^_]+?)_(?:\s|$)`), " $1 "},
		{compile("`([^`]+)`"), "$1"},
		{compile(`(?m)^[•\-\*]\s*$`), ""},
		{compile(`\n{3,}`), "\n\n"},
	}
})

// StripNarration preserves verse and dialogue boundaries, including line
// breaks that the inline emphasis rules can otherwise consume. Strip fenced
// code across lines first so code is never read as a passage.
func StripNarration(input string) string {
	input = strings.ReplaceAll(strings.ReplaceAll(input, "\r\n", "\n"), "\r", "\n")
	input = fencedCode().ReplaceAllString(input, "")
	lines := strings.Split(input, "\n")
	for i, line := range lines {
		lines[i] = Strip(line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// Strip reduces Markdown to text suitable for narration.
func Strip(input string) string {
	for _, rule := range rules() {
		input = rule.pattern.ReplaceAllString(input, rule.replacement)
	}
	return strings.TrimSpace(input)
}
