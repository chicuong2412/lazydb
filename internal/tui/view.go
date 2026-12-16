package tui

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yourname/lazydb/internal/provider"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const layoutRows = 9 // Heading, footer, status, pane borders, scrollbar, and pager.

var (
	surface    = lipgloss.NewStyle().Background(lipgloss.Color("#393633")).Foreground(lipgloss.Color("#EEE0BA"))
	paneColors = ansi.NewStyle().BackgroundColor(surface.GetBackground()).ForegroundColor(surface.GetForeground()).String()
	paneResets = strings.NewReplacer(ansi.ResetStyle, paneColors, "\x1b[0m", paneColors)
	accent     = lipgloss.NewStyle().Foreground(lipgloss.Color("#92B5A8")).Bold(true)
	muted      = lipgloss.NewStyle().Foreground(lipgloss.Color("#8E8479"))
	track      = lipgloss.NewStyle().Background(lipgloss.Color("#201E1D"))
	thumbStyle = lipgloss.NewStyle().Background(lipgloss.Color("#43544E"))
	focusStyle = lipgloss.NewStyle().Bold(true).Reverse(true)
)

func (m *Model) resize(w, h int) {
	m.width, m.height = w, h
	m.sideWidth = min(38, max(14, w/3-2))
	m.rightWidth = max(1, w-m.rightOrigin()-2)
	paneHeight := h - tabRow
	m.editorHeight = max(2, (paneHeight-layoutRows)/4)
	m.resultsHeight = max(1, paneHeight-layoutRows-m.editorHeight)
	switch {
	case m.resultsOnly():
		m.resultsHeight = max(1, paneHeight-7)
	case m.expandedPane == editorPanel:
		m.editorHeight = max(1, paneHeight-5)
	}
	m.editor.SetWidth(m.rightWidth)
	m.editor.SetHeight(m.editorHeight)
	resultSizeChanged := m.results.Width() != m.rightWidth || m.results.Height() != m.resultsHeight
	m.results.SetWidth(m.rightWidth)
	m.results.SetHeight(m.resultsHeight)
	if resultSizeChanged {
		m.revealCell()
	}
	if m.recordEdit != nil {
		m.resizeRecordEditor()
	}
	if m.form != nil {
		for i := range m.form.inputs {
			m.form.inputs[i].SetWidth(max(10, min(78, w-4)-13))
		}
	}
}

func (m *Model) rightOrigin() int {
	if m.explorerHidden {
		return 0
	}
	return m.sideWidth + 2
}

func (m *Model) resultsTop() int {
	if m.resultsOnly() {
		return 1 + tabRow
	}
	return m.editorHeight + 3 + tabRow
}

func (m *Model) View() tea.View {
	content := "Resize terminal to at least 42×15"
	if m.width >= 42 && m.height >= 15 {
		status := m.status
		if m.busy != "" {
			status = m.busy + "…"
		}
		if m.form != nil || m.dialog != "" {
			content = m.dialogView()
		} else {
			heading := "LazyDB  •  Not connected"
			switch {
			case m.profile.ID != "" && !m.bufferConnected():
				heading = "LazyDB  •  Reconnect: " + clean(m.profile.Name)
			case m.session != nil:
				heading = "LazyDB  •  Connected: " + clean(m.active.Name) + "  [" + clean(m.active.Provider) + "]"
			}
			if m.database != "" {
				heading += "  /  " + clean(m.database)
			} else if m.bufferConnected() && m.active.Provider == "postgres" {
				heading += "  /  default database"
			}
			rows := m.treeRows()
			node, _ := m.selectedNode(rows)
			editorTitle := "[q] Query"
			if m.editing {
				editorTitle += " · Insert"
			} else if m.visual {
				editorTitle += " · Visual"
			}
			editor := paneBox(editorTitle, m.queryView(), m.rightWidth, m.editorHeight, m.panel == editorPanel)
			resultBody := m.resultView() + "\n" + m.resultsBar() + "\n" + m.pagerView()
			results := paneBox("[r] Results", resultBody, m.rightWidth, m.resultsHeight+2, m.panel == resultsPanel)
			panes := editor + "\n" + results
			switch {
			case m.resultsOnly():
				panes = results
			case m.expandedPane == editorPanel:
				panes = editor
			}
			panes = m.tabsView() + "\n" + panes
			if !m.explorerHidden {
				left := paneBox("[e] Explorer", m.sidebar(rows), m.sideWidth, m.height-5, m.panel == sidebarPanel)
				panes = lipgloss.JoinHorizontal(lipgloss.Top, left, panes)
			}
			content = surface.Render(ansi.Truncate(heading, m.width, "…")) + "\n" + panes
			hint := "Enter: expand/collapse"
			switch {
			case m.busy != "":
				hint = "Ctrl+C: cancel"
			case m.panel == editorPanel:
				hint = "i: edit  v: select  F5: run"
				if m.editing {
					hint = "Esc: stop editing  F5: run"
					if m.active.Provider == "postgres" {
						hint = "F3: suggestions  F5: run"
						if m.completion != nil && m.busy == "" {
							hint = "↑/↓: pick  Enter/Tab: use  Esc: close"
						}
					}
				} else if m.visual {
					hint = "Arrows: select  i: edit  F5: run"
				}
			case m.panel == resultsPanel:
				hint = "j/k: scroll  ←/→: columns"
				if len(m.resultColumns) > 0 {
					hint = "Arrows: cell  Ctrl+N/P: page"
				}
				if m.canEditResult() {
					hint = "F7: edit record  " + hint
				}
			case len(m.profiles) == 0:
				hint = "a: add connection"
			case node.kind == objectNode || node.kind == columnNode:
				hint = "s: query top 100  F6: preview"
			}
			help := "?: help"
			if m.editing {
				help = "F1: help"
			}
			content += "\n" + surface.Width(m.width).Render(help+"  "+ansi.Truncate(hint+"  Ctrl+T: new tab  Tab: next pane", m.width-len(help)-2, "…"))
		}
		content += "\n" + accent.Render(ansi.Truncate(clean(status), m.width, "…"))
		content = m.completionView(content)
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	if m.width >= 42 && m.height >= 15 && m.dialog == "record" && m.recordEdit != nil && m.busy == "" {
		if cursor := m.recordEdit.input.Cursor(); cursor != nil {
			x, y, _, _ := m.recordEditorBounds()
			cursor.Position.X += x + 1
			cursor.Position.Y += y + 1
			v.Cursor = cursor
		}
	}
	if m.panel == editorPanel && m.width >= 42 && m.height >= 15 && m.form == nil && m.dialog == "" {
		if cursor := m.editor.Cursor(); cursor != nil {
			cursor.Position.X += m.rightOrigin() + 1
			cursor.Position.Y += 2 + tabRow
			v.Cursor = cursor
		}
	}
	return v
}

func (m *Model) queryView() string {
	lines := strings.Split(m.editor.View(), "\n")
	for i, line := range lines {
		// Textarea padding may reset the background before emitting blank cells.
		// Let paneBox paint those rows, while preserving the active cursor line.
		if !(m.editing && i == m.editor.Line()-m.editor.ScrollYOffset()) && strings.TrimSpace(ansi.Strip(line)) == "" {
			lines[i] = ""
		}
	}
	view := strings.Join(lines, "\n")
	if m.profile.Provider == "postgres" || m.profile.ID == "" && m.active.Provider == "postgres" {
		return highlightSQL(view)
	}
	return view
}

func paneBox(title, body string, width, height int, focused bool) string {
	if width < 17 && strings.HasPrefix(title, "[") {
		title = title[4:]
	}
	border := muted.Inherit(surface)
	label := " " + title + " "
	if focused {
		border = accent.Inherit(surface)
		label = " > " + title + " "
	}
	label = ansi.Truncate(label, width-1, "…")
	var out strings.Builder
	out.WriteString(border.Render("╭─" + label + strings.Repeat("─", width-1-lipgloss.Width(label)) + "╮"))
	lines := strings.Split(body, "\n")
	for i := range height {
		line := ""
		if i < len(lines) {
			line = ansi.Truncate(lines[i], width, "")
		}
		out.WriteString("\n" + border.Render("│") + paintPaneRow(line, width) + border.Render("│"))
	}
	out.WriteString("\n" + border.Render("╰"+strings.Repeat("─", width)+"╯"))
	return out.String()
}

func paintPaneRow(line string, width int) string {
	// Nested styles reset both colors. Restore the pane colors before drawing more cells.
	line = paneResets.Replace(line)
	return paneColors + line + strings.Repeat(" ", width-lipgloss.Width(line)) + ansi.ResetStyle
}

func (m *Model) resultsBar() string {
	if m.resultWidth <= m.rightWidth {
		return ""
	}
	thumb := max(1, m.rightWidth*m.rightWidth/m.resultWidth)
	start := int(math.Round(float64(m.rightWidth-thumb) * m.results.HorizontalScrollPercent()))
	return track.Render(strings.Repeat(" ", start)) + thumbStyle.Render(strings.Repeat("━", thumb)) + track.Render(strings.Repeat(" ", m.rightWidth-start-thumb))
}

func (m *workspaceBuffer) setResult(content string, columnsEnd []int) {
	m.recordSource = nil
	m.page = 0
	m.resultHeader, m.resultLines = "", nil
	if len(columnsEnd) > 0 {
		var body string
		m.resultHeader, body, _ = strings.Cut(content, "\n")
		if body != "" {
			m.resultLines = strings.Split(body, "\n")
		}
	}
	m.resultColumns = columnsEnd
	if len(m.resultLines) > 0 {
		m.showPage()
		return
	}
	m.setResultContent(content)
}

func (m *workspaceBuffer) setDocuments(documents []string) {
	m.recordSource = nil
	m.page, m.resultColumns = 0, nil
	m.resultHeader, m.resultLines = "", documents
	if len(documents) == 0 {
		m.setResultContent("No documents")
		return
	}
	m.showPage()
}

func (m *workspaceBuffer) setResultContent(content string) {
	m.resultWidth = lipgloss.Width(content)
	m.cellRow, m.cellColumn = 1, 0
	m.results.SetContent(content)
	m.results.GotoTop()
	m.results.SetXOffset(0)
	m.results.StyleLineFunc = nil
	if len(m.resultColumns) > 0 {
		m.results.StyleLineFunc = func(index int) lipgloss.Style {
			switch {
			case index == 0:
				return accent.Background(lipgloss.Color("#504A46"))
			case index%2 == 1:
				return surface.Background(lipgloss.Color("#434640"))
			default:
				return surface
			}
		}
	}
}

func (m *Model) resultView() string {
	if len(m.resultColumns) == 0 || m.results.TotalLineCount() <= 1 {
		return m.results.View()
	}
	viewport := m.results
	// Style only the visible copy; navigation keeps the original table text untouched.
	start, end := m.cellBounds()
	var ranges [][]int
	lineStart := 0
	for row, line := range strings.Split(viewport.GetContent(), "\n") {
		if row == m.cellRow {
			left := len(ansi.Cut(line, 0, start))
			right := len(ansi.Cut(line, 0, end))
			ranges = [][]int{{lineStart + left, lineStart + right}}
			break
		}
		lineStart += len(line) + 1
	}
	viewport.HighlightStyle = lipgloss.NewStyle().Background(lipgloss.Color("#F5C451")).Foreground(lipgloss.Color("#24211D"))
	viewport.SelectedHighlightStyle = viewport.HighlightStyle
	x, y := viewport.XOffset(), viewport.YOffset()
	viewport.SetHighlights(ranges)
	viewport.SetXOffset(x)
	viewport.SetYOffset(y)
	return viewport.View()
}

func (m *Model) sidebar(rows []treeNode) string {
	var lines []string
	start, end := m.sidebarRange(len(rows))
	hovered := -1
	if pos := m.hover; pos != nil && pos.X > 0 && pos.X < m.sideWidth && pos.Y >= 2 && start+pos.Y-2 < end {
		hovered = start + pos.Y - 2
	}
	for index := start; index < end; index++ {
		node := rows[index]
		prefix := "  "
		if index == m.selected {
			prefix = "> "
		}
		marker, label, depth := "▸ ", "", 0
		if m.expanded(node) {
			marker = "▾ "
		}
		switch node.kind {
		case connectionNode:
			p := m.profiles[node.profile]
			engine := "PG"
			if p.Provider == "mongodb" {
				engine = "MONGO"
			}
			label = p.Name + " [" + engine + "]"
			if p.ID == m.active.ID {
				marker += "* "
			}
		case databasesNode:
			label, depth = "Databases", 1
		case databaseNode:
			label, depth = node.database, 2
			if node.database == m.database {
				marker += "* "
			}
		case objectsNode:
			label, depth = "Tables", 3
			if m.active.Provider == "mongodb" {
				label = "Collections"
			}
		case schemaNode:
			label, depth = "["+node.schema+"]", 4
		case objectNode:
			label, depth = node.object.Name, 4
			if node.schema != "" {
				depth = 5
			}
			if m.active.Provider == "mongodb" {
				marker = "· "
			}
		case columnNode:
			label, marker, depth = node.column.Name+"  "+node.column.Type, "", 6
		}
		depth = min(depth, max(0, (m.sideWidth-10)/2))
		// Clip whole rows before Lip Gloss can wrap long object names.
		guide := ""
		if depth > 0 {
			guide = strings.Repeat("│ ", depth-1) + "├─"
		}
		text := ansi.Truncate(marker+clean(label), m.sideWidth-3-lipgloss.Width(guide), "…")
		if node.kind == columnNode || node.kind == schemaNode {
			text = muted.Render(text)
		}
		if index == m.selected {
			if m.panel == sidebarPanel {
				text = focusStyle.Render(text)
			} else {
				text = accent.Render(text)
			}
		}
		line := prefix + muted.Render(guide) + text
		if index == hovered {
			line = surface.Background(lipgloss.Color("#43544E")).Render(ansi.Strip(line) + strings.Repeat(" ", m.sideWidth-1-lipgloss.Width(line)))
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "a: add connection"
	}
	if visible := m.height - 5; len(rows) > visible {
		thumb := max(1, visible*visible/len(rows))
		top := start * (visible - thumb) / (len(rows) - visible)
		for i, line := range lines {
			mark := track.Render(" ")
			if i >= top && i < top+thumb {
				mark = thumbStyle.Render(" ")
			}
			lines[i] = line + strings.Repeat(" ", m.sideWidth-1-lipgloss.Width(line)) + mark
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) popupWidth() int      { return max(1, min(78, m.width-4)) }
func (m *Model) popupEditHeight() int { return max(1, m.height-recordFooterRows-7) }

func (m *Model) popupOffset(rows int) (int, int) {
	return max(0, (m.width-m.popupWidth()-2)/2), max(0, (m.height-rows-3)/2)
}

func (m *Model) popup(title, body string, rows int) string {
	x, y := m.popupOffset(rows)
	box := paneBox(title, body, m.popupWidth(), rows, true)
	indent := strings.Repeat(" ", x)
	return strings.Repeat("\n", y) + indent + strings.ReplaceAll(box, "\n", "\n"+indent)
}

func (m *Model) dialogView() string {
	if m.recordEdit != nil {
		label := clean(m.recordEdit.Label)
		if m.busy != "" {
			return m.popup("Save record", label+"\nCtrl+C: cancel", 2)
		}
		if m.dialog == "save-record" {
			return m.popup("Save changes to one record?", label+"\n"+m.recordButtonsView()+"\nF2: save  Esc: back", recordConfirmRows)
		}
		title := fmt.Sprintf("%s · Edit JSON: %s", m.recordEdit.mode, label)
		hint := recordSyntax(m.recordEdit.input.Value())
		if hint == "" {
			hint = "JSON syntax OK"
		}
		resize, escape := "expand", "close"
		if m.recordEdit.expanded {
			resize = "shrink"
		}
		if m.recordEdit.mode != recordNormal {
			escape = "normal"
		}
		shortcuts := "F2: review  F4: " + resize + "  Esc: " + escape
		body := m.recordEdit.input.View() + "\n" + clean(hint) + "\n" + m.recordButtonsView() + "\n" + shortcuts
		if m.recordEdit.expanded {
			_, _, width, height := m.recordEditorBounds()
			return paneBox(title, body, width, height+recordFooterRows, true)
		}
		return m.popup(title, body, m.popupEditHeight()+recordFooterRows)
	}
	if m.form != nil {
		f := m.form
		if f.request != nil {
			label := "Password"
			if f.request.profile.SecretKind == "uri" {
				label = "Full URI"
			}
			return m.popup(clean(f.request.profile.Name), label+": "+f.inputs[0].View()+"\nEnter: submit   Esc: cancel", 2)
		}
		title := "Add connection"
		if f.profile.ID != "" {
			title = "Edit connection"
		}
		lines := []string{"Tab: field  Enter: save  F2: test", "Esc: close"}
		for i, input := range f.inputs {
			label := fmt.Sprintf("  %-10s", labels[i])
			if i == f.field {
				label = focusStyle.Render(fmt.Sprintf("> %-10s", labels[i]))
			}
			lines = append(lines, label+" "+input.View())
		}
		return m.popup(title, strings.Join(lines, "\n"), len(lines))
	}
	if m.dialog == "remove" {
		node, _ := m.selectedNode(m.treeRows())
		return ansi.Truncate("Remove local profile "+clean(m.profiles[node.profile].Name)+"?", m.width, "…") + "\ny: remove   n / Esc: cancel"
	}
	if m.dialog == "close-buffer" {
		return m.popup("Close "+clean(m.pendingClose.title)+"?", "Discard query draft? y: discard  Esc: keep", 1)
	}
	return paneBox("Help", strings.Join([]string{
		"e/q/r: Explorer / Query / Results",
		"Ctrl+E/Q/R: toggle / expand panes",
		"i: edit  v: select  F3: SQL suggestion",
		"Ctrl+N/P: next / previous page",
		"Ctrl+F/End: first / last page  p: size",
		"a/E/d/t: add / edit / remove / test",
		"F5: run  s: query top 100  F6: preview",
		"Ctrl+T/W: new / close tab",
		"Ctrl+Left/Right: switch tabs",
		"F7: edit selected record as JSON",
		"Ctrl+C: cancel query or quit",
		"Esc / ? / F1: close help",
	}, "\n"), m.width-2, m.height-3, true)
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func renderResult(result *provider.Result) (string, []int) {
	if len(result.Columns) == 0 {
		return clean(result.Message), nil
	}
	widths := make([]int, len(result.Columns))
	rows := make([][]string, 0, len(result.Rows)+1)
	rows = append(rows, result.Columns)
	for _, row := range result.Rows {
		cells := make([]string, len(row))
		for i, value := range row {
			switch value := value.(type) {
			case nil:
				cells[i] = "NULL"
			case [16]byte:
				cells[i] = fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:])
			case map[string]any, []any:
				if data, err := json.Marshal(value); err == nil {
					cells[i] = string(data)
				} else {
					cells[i] = fmt.Sprint(value)
				}
			default:
				cells[i] = fmt.Sprint(value)
			}
		}
		rows = append(rows, cells)
	}
	for _, row := range rows {
		for i, value := range row {
			widths[i] = max(1, widths[i], min(48, lipgloss.Width(clean(value))))
		}
	}
	// ponytail: fixed cell width keeps the table scannable; add cell inspection when needed.
	var out strings.Builder
	for _, row := range rows {
		for j, value := range row {
			cell := ansi.Truncate(clean(value), widths[j], "…")
			out.WriteString(cell + strings.Repeat(" ", widths[j]-lipgloss.Width(cell)))
			if j+1 < len(row) {
				out.WriteString("   ")
			}
		}
		out.WriteByte('\n')
	}
	ends := make([]int, len(widths))
	x := 0
	for i, width := range widths {
		ends[i] = x + width
		x = ends[i] + 3
	}
	return strings.TrimSuffix(out.String(), "\n"), ends
}

func renderDocuments(documents []map[string]any) []string {
	lines := make([]string, len(documents))
	for i, doc := range documents {
		data, err := bson.MarshalExtJSONIndent(doc, false, false, "", "  ")
		if err != nil {
			lines[i] = "Unable to render document"
			continue
		}
		lines[i] = string(data)
	}
	return lines
}
