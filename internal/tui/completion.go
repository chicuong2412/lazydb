package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yourname/lazydb/internal/connection"
	"github.com/yourname/lazydb/internal/provider"
)

type catalogColumn struct{ schema, table, column, dataType string }
type catalogLoaded struct {
	database string
	columns  []catalogColumn
	err      error
	request  *catalogRequest
}
type catalogRequest struct{ _ byte }
type completionItem struct {
	text, label string
	replace     int
}
type serverCompletions struct {
	list  *sqlCompletion
	items []completionItem
	err   error
}
type sqlCompletion struct {
	items       []completionItem
	selected    int
	prefix      string
	serverItems []completionItem
}

const completionCatalog = `SELECT t.table_schema::text, t.table_name::text, coalesce(c.column_name::text, ''), coalesce(c.data_type::text, '')
FROM information_schema.tables t LEFT JOIN information_schema.columns c USING (table_schema, table_name)
WHERE t.table_schema NOT IN ('pg_catalog', 'information_schema')
ORDER BY t.table_schema, t.table_name, c.ordinal_position`

func (m *Model) loadCompletionCatalog() tea.Cmd {
	if m.active.Provider != "postgres" || !m.bufferConnected() || m.catalogRequests[m.database] != nil {
		return nil
	}
	if _, loaded := m.catalog[m.database]; loaded {
		return nil
	}
	if m.catalogRequests == nil {
		m.catalogRequests = make(map[string]*catalogRequest)
	}
	session, database := m.session, m.database
	request := &catalogRequest{}
	m.catalogRequests[database] = request
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), connection.ConnectTimeout)
		defer cancel()
		result, err := session.Execute(ctx, provider.Query{Database: database, Text: completionCatalog, MaxRows: 20000})
		out := catalogLoaded{database: database, err: err, request: request}
		if err == nil {
			for _, row := range result.Rows {
				if len(row) == 4 {
					out.columns = append(out.columns, catalogColumn{fmt.Sprint(row[0]), fmt.Sprint(row[1]), fmt.Sprint(row[2]), fmt.Sprint(row[3])})
				}
			}
		}
		return out
	}
}

func (m *Model) completeKey(key string) (bool, tea.Cmd) {
	if m.panel != editorPanel || !m.editing || m.active.Provider != "postgres" || m.profile.ID != m.active.ID || m.editor.HasSelection() {
		m.completion = nil
		return false, nil
	}
	if key == "f3" || key == "ctrl+space" {
		m.completion = &sqlCompletion{}
		m.resetCompletion()
		catalog := m.loadCompletionCatalog()
		if m.PostgresLanguageServer == nil {
			return true, catalog
		}
		enabled, err := m.PostgresLanguageServer()
		if err != nil {
			m.status = err.Error()
		}
		if !enabled || err != nil {
			return true, catalog
		}
		list, text, cursor := m.completion, m.editor.Value(), m.queryCursor()
		return true, tea.Batch(catalog, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 2*connection.ConnectTimeout)
			defer cancel()
			items, err := requestPostgresCompletions(ctx, text, cursor)
			return serverCompletions{list, items, err}
		})
	}
	list := m.completion
	if list == nil {
		return false, nil
	}
	switch key {
	case "esc":
		m.completion = nil
	case "up", "down":
		if len(list.items) > 0 {
			delta := 1
			if key == "up" {
				delta = -1
			}
			list.selected = (list.selected + delta + len(list.items)) % len(list.items)
		}
	case "enter", "tab":
		if len(list.items) == 0 {
			m.completion = nil
			return false, nil
		}
		item := list.items[list.selected]
		replace := item.replace
		if replace < 0 {
			replace = utf8.RuneCountInString(list.prefix)
		}
		for range replace {
			m.editor, _ = m.editor.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
		}
		var cmd tea.Cmd
		m.editor, cmd = m.editor.Update(tea.PasteMsg{Content: item.text})
		m.completion = nil
		return true, cmd
	case "f5", "f6", "f7", "ctrl+e", "ctrl+q", "ctrl+r", "shift+tab":
		m.completion = nil
		return false, nil
	default:
		return false, nil
	}
	return true, nil
}

func (m *Model) resetCompletion() {
	if m.completion == nil {
		return
	}
	prefix, items := completionItems(m.editor.Value(), m.queryCursor(), m.catalog[m.database])
	m.completion = &sqlCompletion{prefix: prefix, items: items}
}

func (m *Model) refreshCompletion(server []completionItem) {
	list := m.completion
	list.serverItems = server
	prefix, local := completionItems(m.editor.Value(), m.queryCursor(), m.catalog[m.database])
	list.prefix, list.selected = prefix, 0
	list.items = nil
	seen := make(map[string]bool)
	for _, group := range [][]completionItem{server, local} {
		for _, item := range group {
			if !seen[item.text] {
				seen[item.text] = true
				list.items = append(list.items, item)
			}
		}
	}
}

func (m *Model) autoComplete() {
	text, cursor := m.editor.Value(), m.queryCursor()
	if cursor == 0 || m.editor.HasSelection() {
		return
	}
	last, _ := utf8.DecodeLastRuneInString(text[:cursor])
	prefix, items := completionItems(text, cursor, m.catalog[m.database])
	context := completionClause(text[:cursor-len(prefix)])
	show := utf8.RuneCountInString(prefix) >= 2 || last == '.'
	if !show && (prefix != "" || context != "") {
		for _, item := range items {
			if strings.Contains(item.label, " · column · ") || strings.Contains(item.label, " · table · ") {
				show = true
				break
			}
		}
	}
	if len(items) > 0 && show && (len(items) > 1 || items[0].text != prefix) {
		m.completion = &sqlCompletion{prefix: prefix, items: items}
	}
}

func completionClause(before string) string {
	before = strings.TrimSpace(before)
	clause := ""
	scanSQL(before, func(_, end int, token string) bool {
		if end == len(before) {
			switch strings.ToUpper(token) {
			case "FROM", "JOIN":
				clause = "table"
			case "SELECT", "WHERE", "ON", "AND", "OR", "BY", "HAVING", "DISTINCT":
				clause = "column"
			}
		}
		return true
	})
	return clause
}

var simpleSQLName = regexp.MustCompile(`^[a-z_][a-z0-9_$]*$`)

func sqlName(name string) string {
	if simpleSQLName.MatchString(name) && !strings.Contains(sqlKeywords, " "+strings.ToUpper(name)+" ") {
		return name
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// ponytail: scan simple FROM/JOIN sources; add a SQL parser for nested scopes, CTEs and derived tables.
func completionItems(text string, cursor int, catalog []catalogColumn) (string, []completionItem) {
	var tokens []string
	var prefix string
	var blocked bool
	scanSQL(text, func(start, end int, token string) bool {
		comment := strings.HasPrefix(token, "--") || strings.HasPrefix(token, "/*")
		if start < cursor && cursor <= end {
			switch {
			case comment, strings.ContainsAny(token[:1], "'\"$"), len(token) > 1 && token[1] == '\'':
				blocked = true
			case cursor < end:
				blocked = true
			case !strings.ContainsAny(token, ";") && !strings.ContainsAny(token[:1], "0123456789"):
				prefix = token
			}
		}
		return true
	})
	if blocked {
		return "", nil
	}
	statement := currentSQL(text, cursor)
	end := 0
	scanSQL(statement, func(start, stop int, token string) bool {
		if strings.Contains(statement[end:start], ".") {
			tokens = append(tokens, ".")
		}
		if !strings.HasPrefix(token, "--") && !strings.HasPrefix(token, "/*") {
			tokens = append(tokens, token)
		}
		end = stop
		return true
	})
	name := func(token string) string {
		if strings.HasPrefix(token, `"`) && strings.HasSuffix(token, `"`) && len(token) > 1 {
			return strings.ReplaceAll(token[1:len(token)-1], `""`, `"`)
		}
		return strings.ToLower(token)
	}
	qualified := strings.TrimRight(text[:cursor-len(prefix)], " \t")
	qualifier := ""
	if strings.HasSuffix(qualified, ".") {
		qualified = strings.TrimRight(strings.TrimSuffix(qualified, "."), " \t")
		scanSQL(qualified, func(_, end int, token string) bool {
			if end == len(qualified) {
				qualifier = name(token)
			}
			return true
		})
	}
	type source struct{ schema, table, alias string }
	var sources []source
	for i, token := range tokens {
		if !(strings.EqualFold(token, "from") || strings.EqualFold(token, "join")) || i+1 >= len(tokens) {
			continue
		}
		src := source{table: name(tokens[i+1])}
		j := i + 2
		if j+1 < len(tokens) && tokens[j] == "." {
			src.schema, src.table, j = src.table, name(tokens[j+1]), j+2
		}
		if j < len(tokens) && strings.EqualFold(tokens[j], "as") {
			j++
		}
		if j < len(tokens) && (simpleSQLName.MatchString(strings.ToLower(tokens[j])) || strings.HasPrefix(tokens[j], `"`)) && !strings.Contains(sqlKeywords, " "+strings.ToUpper(tokens[j])+" ") {
			src.alias = name(tokens[j])
		}
		sources = append(sources, src)
	}
	var items []completionItem
	seen := map[string]bool{}
	add := func(match, text, label string) {
		if strings.HasPrefix(strings.ToLower(match), strings.ToLower(prefix)) && !seen[text] {
			seen[text] = true
			items = append(items, completionItem{text, label, -1})
		}
	}
	clause := completionClause(text[:cursor-len(prefix)])
	tableContext := qualifier == "" && clause == "table"
	for _, c := range catalog {
		if tableContext {
			break
		}
		if c.column == "" {
			continue
		}
		if qualifier == "" && len(sources) == 0 && (prefix != "" || clause == "column") {
			add(c.column, sqlName(c.column), c.column+" · column · "+c.table+" · "+c.dataType)
		}
		for _, src := range sources {
			if src.table == c.table && (src.schema == "" || src.schema == c.schema) && (qualifier == "" || qualifier == src.alias || qualifier == src.table) {
				add(c.column, sqlName(c.column), c.column+" · column · "+c.table+" · "+c.dataType)
			}
		}
	}
	for _, c := range catalog {
		if qualifier == c.schema {
			add(c.table, sqlName(c.table), c.table+" · table · "+c.schema)
		} else if qualifier == c.table && c.column != "" {
			add(c.column, sqlName(c.column), c.column+" · column · "+c.dataType)
		} else if qualifier == "" {
			add(c.table, sqlName(c.schema)+"."+sqlName(c.table), c.table+" · table · "+c.schema)
			add(c.schema, sqlName(c.schema)+".", c.schema+" · schema")
		}
	}
	if qualifier == "" {
		for _, word := range strings.Fields(sqlKeywords) {
			if prefix != "" && prefix == strings.ToLower(prefix) {
				word = strings.ToLower(word)
			}
			add(word, word, word+" · keyword")
		}
		for _, fn := range strings.Fields("count sum avg min max coalesce nullif lower upper length now date_trunc jsonb_build_object string_agg array_agg") {
			add(fn, fn+"(", fn+" · function")
		}
	}
	return prefix, items
}

func (m *Model) completionView(content string) string {
	list := m.completion
	if list == nil || !m.editing || m.panel != editorPanel || m.dialog != "" || m.form != nil || m.busy != "" {
		return content
	}
	lines := strings.Split(content, "\n")
	width := min(54, m.rightWidth)
	if width < 8 || len(lines) < 9 {
		return content
	}
	items := []string{"No matches"}
	if len(list.items) > 0 {
		count := min(6, len(list.items))
		start := max(0, list.selected-count+1)
		items = make([]string, 0, count)
		for i, item := range list.items[start : start+count] {
			label := clean(item.label)
			if i+start == list.selected {
				label = focusStyle.Render("> " + label)
			} else {
				label = "  " + label
			}
			items = append(items, label)
		}
	}
	box := strings.Split(paneBox(fmt.Sprintf("SQL suggestions (%d)", len(list.items)), strings.Join(items, "\n"), width, len(items), true), "\n")
	x, y := m.rightOrigin(), 3+tabRow
	if cursor := m.editor.Cursor(); cursor != nil {
		y += cursor.Position.Y
		if y+len(box) >= len(lines)-1 {
			y -= len(box) + 2
		}
	}
	y = min(max(1, y), len(lines)-len(box)-1)
	for i, line := range box {
		row := lines[y+i]
		lines[y+i] = ansi.Cut(row, 0, x) + line + ansi.Cut(row, x+width+2, m.width)
	}
	return strings.Join(lines, "\n")
}
