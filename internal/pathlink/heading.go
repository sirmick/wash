package pathlink

import (
	"bufio"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	wfs "github.com/sirmick/wash/internal/fs"
)

var heading = regexp.MustCompile("^#{1,6}[ \\t]+(.+)$")
var closingHashes = regexp.MustCompile("[ \\t]+#+$")
var inlineLink = regexp.MustCompile("!?\\[([^]]*)\\]\\([^)]*\\)")

// Match common GitHub-style ATX headings. Unknown anchors fall back to
// opening the document. Ignore example headings in fenced code blocks.
func headingLine(path, fragment string) int {
	target, err := url.PathUnescape(fragment)
	if err != nil {
		return 0
	}
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	scan := bufio.NewScanner(io.LimitReader(f, wfs.EditorReadLimit))
	scan.Buffer(nil, wfs.EditorReadLimit)
	seen := map[string]int{}
	fence := ""
	for line := 1; scan.Scan(); line++ {
		raw := scan.Text()
		s := strings.TrimLeft(raw, " ")
		if len(raw)-len(s) > 3 {
			continue
		}
		if fence != "" {
			if strings.HasPrefix(s, fence) && strings.TrimSpace(strings.TrimLeft(s, fence[:1])) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(s, "~~~") || strings.HasPrefix(s, "```") {
			fence = s[:len(s)-len(strings.TrimLeft(s, s[:1]))]
			continue
		}
		m := heading.FindStringSubmatch(strings.TrimSpace(s))
		if m == nil {
			continue
		}
		text := inlineLink.ReplaceAllString(closingHashes.ReplaceAllString(m[1], ""), "$1")
		base := strings.Map(func(r rune) rune {
			switch {
			case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '-' || r == '_':
				return unicode.ToLower(r)
			case r == ' ':
				return '-'
			}
			return -1
		}, text)
		slug := base
		for seen[slug] != 0 {
			slug = base + "-" + strconv.Itoa(seen[base])
			seen[base]++
		}
		seen[slug] = 1
		if slug == target {
			return line
		}
	}
	return 0
}
