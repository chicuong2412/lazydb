package tui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

var sqlToken = regexp.MustCompile(`--[^\n]*|/\*|[eE]'(?:\\[\s\S]|''|[^'\\])*'?|'(?:''|[^'])*'?|"(?:""|[^"])*"?|\$(?:[a-zA-Z_][a-zA-Z_0-9]*)?\$|[\pL_][\pL\pN_$]*|[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?|;`)

const sqlKeywords = " SELECT FROM WHERE JOIN LEFT RIGHT FULL INNER OUTER CROSS ON AS AND OR NOT NULL TRUE FALSE IS IN EXISTS BETWEEN LIKE ILIKE DISTINCT GROUP BY HAVING ORDER ASC DESC NULLS FIRST LAST LIMIT OFFSET FETCH WITH RECURSIVE UNION ALL INTERSECT EXCEPT CASE WHEN THEN ELSE END CAST OVER PARTITION WINDOW VALUES INSERT INTO UPDATE SET DELETE RETURNING CREATE ALTER DROP TABLE VIEW BEGIN COMMIT ROLLBACK EXPLAIN SHOW "

func scanSQL(text string, visit func(start, end int, token string) bool) {
	for offset := 0; offset < len(text); {
		match := sqlToken.FindStringIndex(text[offset:])
		if match == nil {
			return
		}
		start, end := offset+match[0], offset+match[1]
		token := text[start:end]
		switch {
		case token == "/*":
			for depth := 1; end < len(text) && depth > 0; {
				switch {
				case strings.HasPrefix(text[end:], "/*"):
					depth++
					end += 2
				case strings.HasPrefix(text[end:], "*/"):
					depth--
					end += 2
				default:
					end++
				}
			}
		case token[0] == '$':
			if closeAt := strings.Index(text[end:], token); closeAt >= 0 {
				end += closeAt + len(token)
			} else {
				end = len(text)
			}
		}
		if !visit(start, end, text[start:end]) {
			return
		}
		offset = end
	}
}

func currentSQL(text string, cursor int) string {
	start, end := 0, len(text)
	previous := ""
	scanSQL(text, func(_, next int, token string) bool {
		if token != ";" {
			return true
		}
		if cursor <= next {
			end = next
			return false
		}
		if statement := strings.TrimSpace(text[start : next-1]); statement != "" {
			previous = strings.TrimSpace(text[start:next])
		}
		start = next
		return true
	})
	statement := strings.TrimSpace(text[start:end])
	if statement == "" || statement == ";" {
		return previous
	}
	return statement
}

func (m *Model) queryCursor() int {
	lines := strings.Split(m.editor.Value(), "\n")
	row := min(m.editor.Line(), len(lines)-1)
	line := []rune(lines[row])
	offset := len(string(line[:min(m.editor.Column(), len(line))]))
	for _, previous := range lines[:row] {
		offset += len(previous) + 1
	}
	return offset
}

func highlightSQL(view string) string {
	plain := ansi.Strip(view)
	colors := make(map[int]string)
	scanSQL(plain, func(start, end int, token string) bool {
		var color string
		switch {
		case strings.HasPrefix(token, "--"), strings.HasPrefix(token, "/*"):
			color = "\x1b[38;2;150;145;136m"
		case token[0] == '"', token[0] == '\'', token[0] == '$', len(token) > 1 && token[1] == '\'':
			color = "\x1b[38;2;241;201;99m"
		case token[0] >= '0' && token[0] <= '9':
			color = "\x1b[38;2;226;153;120m"
		case strings.Contains(sqlKeywords, " "+strings.ToUpper(token)+" "):
			color = "\x1b[38;2;214;146;214m"
		}
		if color != "" {
			colors[start], colors[end] = color, "\x1b[38;2;238;224;186m"
		}
		return true
	})
	var out strings.Builder
	var state byte
	active := ""
	restore := false
	for offset := 0; view != ""; {
		seq, _, size, next := ansi.DecodeSequence(view, state, nil)
		if size == 0 {
			break
		}
		state, view = next, view[size:]
		if strings.HasPrefix(seq, "\x1b") {
			out.WriteString(seq)
			restore = true
			continue
		}
		if color, ok := colors[offset]; ok {
			active = color
			restore = true
		}
		if restore && active != "" {
			out.WriteString(active)
		}
		restore = false
		out.WriteString(seq)
		offset += len(seq)
	}
	return out.String()
}
