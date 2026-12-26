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

// Compile only for Markdown inputs. Block rules run before inline syntax.
var rules = sync.OnceValue(func() []rule {
	compile := regexp.MustCompile
	return []rule{
		{compile("(?s)```[\\s\\S]*?```"), ""},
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

// Strip reduces Markdown to text suitable for narration.
func Strip(input string) string {
	for _, rule := range rules() {
		input = rule.pattern.ReplaceAllString(input, rule.replacement)
	}
	return strings.TrimSpace(input)
}
