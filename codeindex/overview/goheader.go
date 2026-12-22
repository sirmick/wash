package overview

import (
	"bytes"
	"fmt"
	"go/build/constraint"
	"go/scanner"
	"go/token"
	"strings"
)

// effectiveGoConstraints retains effective header expressions without evaluating
// them. Modern directives control whenever present. Legacy directives apply only
// in the initial run of // comments ending before a separating blank line.
// Tokenizing comments prevents block-comment contents from becoming directives.
func effectiveGoConstraints(src []byte) ([]string, error) {
	src = bytes.TrimPrefix(src, []byte{0xef, 0xbb, 0xbf})
	legacyEnd := 0
	offset := 0
	for _, line := range bytes.SplitAfter(src, []byte{'\n'}) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			legacyEnd = offset + len(line)
		} else if !bytes.HasPrefix(trimmed, []byte("//")) {
			break
		}
		offset += len(line)
	}
	set := token.NewFileSet()
	file := set.AddFile("header.go", -1, len(src))
	var scan scanner.Scanner
	scan.Init(file, src, nil, scanner.ScanComments)
	var modern string
	var legacy []string
	for {
		pos, tok, text := scan.Scan()
		if tok != token.COMMENT {
			break
		}
		off := file.Offset(pos)
		lineStart := bytes.LastIndexByte(src[:off], '\n') + 1
		// A comment following a block comment on the same line is not a directive.
		if len(bytes.TrimSpace(src[lineStart:off])) != 0 {
			continue
		}
		if constraint.IsGoBuild(text) {
			if modern != "" {
				return nil, fmt.Errorf("multiple //go:build comments")
			}
			if _, err := constraint.Parse(text); err != nil {
				return nil, err
			}
			modern = text
		}
		if off < len(src) && off < legacyEnd && constraint.IsPlusBuild(text) {
			if _, err := constraint.Parse(text); err == nil {
				legacy = append(legacy, text)
			}
		}
	}
	if modern != "" {
		return []string{strings.TrimSpace(modern)}, nil
	}
	return legacy, nil
}
