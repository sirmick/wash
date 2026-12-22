package overview

import (
	"strings"
	"unicode"
)

// cmakeDeclarations lexes comments, bracket arguments and quoted arguments before
// recognizing complete command invocations. It does not evaluate variables/macros.
func cmakeDeclarations(s string) [][2]string {
	var out [][2]string
	bracket := func(i int) (int, bool) {
		if i >= len(s) || s[i] != '[' {
			return i, false
		}
		j := i + 1
		for j < len(s) && s[j] == '=' {
			j++
		}
		if j >= len(s) || s[j] != '[' {
			return i, false
		}
		end := "]" + s[i+1:j] + "]"
		k := strings.Index(s[j+1:], end)
		if k < 0 {
			return len(s), true
		}
		return j + 1 + k + len(end), true
	}
	for i := 0; i < len(s); {
		if unicode.IsSpace(rune(s[i])) {
			i++
			continue
		}
		if s[i] == '#' {
			if end, ok := bracket(i + 1); ok {
				i = end
			} else {
				for i < len(s) && s[i] != '\n' {
					i++
				}
			}
			continue
		}
		start := i
		for i < len(s) && ((s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') || s[i] == '_') {
			i++
		}
		if start == i {
			return out
		}
		name := strings.ToLower(s[start:i])
		for i < len(s) && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i == len(s) || s[i] != '(' {
			return out
		}
		i++
		depth := 1
		first := ""
		unsupportedTarget := false
		for i < len(s) && depth > 0 {
			if unicode.IsSpace(rune(s[i])) {
				i++
				continue
			}
			if s[i] == '#' {
				if end, ok := bracket(i + 1); ok {
					i = end
				} else {
					for i < len(s) && s[i] != '\n' {
						i++
					}
				}
				continue
			}
			if end, ok := bracket(i); ok {
				if first == "" {
					unsupportedTarget = true
				}
				i = end
				continue
			}
			if s[i] == '"' {
				i++
				a := i
				for i < len(s) && s[i] != '"' {
					if s[i] == '\\' {
						i++
					}
					i++
				}
				if i >= len(s) {
					return out
				}
				if first == "" {
					first = s[a:i]
				}
				i++
				continue
			}
			if s[i] == '(' {
				depth++
				i++
				continue
			}
			if s[i] == ')' {
				depth--
				i++
				continue
			}
			a := i
			for i < len(s) && !unicode.IsSpace(rune(s[i])) && !strings.ContainsRune("()#\"", rune(s[i])) {
				i++
			}
			if first == "" {
				first = s[a:i]
			}
		}
		if depth != 0 {
			return out
		}
		if (name == "add_library" || name == "add_executable") && first != "" && !unsupportedTarget {
			out = append(out, [2]string{name, first})
		}
	}
	return out
}
