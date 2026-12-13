package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/yourname/lazydb/internal/connection"
	"github.com/yourname/lazydb/internal/provider"
)

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
	case finished:
		return m, m.finish(msg)
	case catalogLoaded:
		if m.catalogRequests[msg.database] != msg.request {
			return m, nil
		}
		delete(m.catalogRequests, msg.database)
		if msg.err != nil {
			if m.database == msg.database && m.editing {
				m.status = "SQL catalog unavailable: " + msg.err.Error()
			}
		} else {
			if m.catalog == nil {
				m.catalog = make(map[string][]catalogColumn)
			}
			m.catalog[msg.database] = msg.columns
			if m.database == msg.database && m.editing && m.panel == editorPanel && m.dialog == "" && m.form == nil {
				if m.completion != nil {
					m.refreshCompletion(m.completion.serverItems)
				} else {
					m.autoComplete()
				}
			}
		}
		return m, nil
	case serverCompletions:
		if m.completion != msg.list {
			return m, nil
		}
		if msg.err != nil {
			m.status = "Postgres Language Server unavailable; showing built-in suggestions"
		} else {
			m.refreshCompletion(msg.items)
		}
		return m, nil
	case recordDraft:
		m.finishRecordDraft(msg)
		return m, nil
	case tea.MouseMsg:
		return m, m.updateMouse(msg)
	case tea.KeyPressMsg:
		key := msg.String()
		if m.form == nil && (key == "f1" || key == "?" && !m.editing) && (m.dialog == "" || m.dialog == "help") {
			if m.dialog == "help" {
				m.dialog = ""
			} else {
				m.dialog = "help"
			}
			return m, nil
		}
		if key == "ctrl+c" {
			if m.cancel != nil {
				m.cancel()
				if m.busy == "Running query" {
					m.busy = "Canceling query"
				}
				return m, nil
			}
			return m, tea.Quit
		}
		if m.busy != "" {
			if key == "ctrl+g" && m.form == nil {
				m.quitting = true
				m.cancel()
			}
			return m, nil
		}
		if m.recordEdit != nil {
			return m, m.updateRecordEditor(msg)
		}
		if m.form != nil {
			return m, m.updateForm(msg)
		}
		if m.dialog != "" {
			return m, m.updateDialog(key)
		}
		if handled, cmd := m.completeKey(key); handled {
			return m, cmd
		}
		if handled, cmd := m.shortcut(key); handled {
			return m, cmd
		}
	}
	var cmd tea.Cmd
	if m.recordEdit != nil && m.dialog == "record" && m.busy == "" {
		m.recordEdit.input, cmd = m.recordEdit.input.Update(msg)
	} else if m.form != nil {
		f := m.form
		f.inputs[f.field], cmd = f.inputs[f.field].Update(msg)
	} else if m.editing && m.dialog == "" {
		before, line, column := m.editor.Value(), m.editor.Line(), m.editor.Column()
		m.editor, cmd = m.editor.Update(msg)
		if m.completion != nil {
			if m.editor.HasSelection() {
				m.completion = nil
			} else if before != m.editor.Value() || line != m.editor.Line() || column != m.editor.Column() {
				m.resetCompletion()
			}
		} else if key, ok := msg.(tea.KeyPressMsg); ok && key.Text != "" && m.busy == "" && m.active.Provider == "postgres" {
			m.autoComplete()
		}
	} else if m.panel == resultsPanel && m.dialog == "" {
		m.results, cmd = m.results.Update(msg)
	}
	return m, cmd
}

func (m *Model) finish(out finished) tea.Cmd {
	m.busy, m.cancel = "", nil
	if out.session != nil {
		m.catalog, m.catalogRequests = nil, nil
		m.session, m.active = out.session, out.request.profile
		m.database, m.serverOpen, m.databases = m.active.Database, true, nil
		m.databasesHidden = false
		m.branches = make(map[string]*databaseBranch)
		for i, p := range m.profiles {
			if p.ID == m.active.ID {
				m.restoreSelection(treeNode{kind: connectionNode, profile: i})
				break
			}
		}
		m.setResult("", nil)
	}
	if m.quitting {
		return tea.Quit
	}
	if out.saved {
		source := m.recordSource
		m.recordEdit, m.dialog = nil, ""
		m.setResult("Record saved; refreshing results…", nil)
		return m.runPreview(source, true)
	}
	if out.err != nil {
		m.status = out.err.Error()
		if out.table != nil {
			table := m.branches[out.table.database].tables[out.table.object]
			if !table.loaded {
				table.open = false
			}
		}
		if out.database != "" && !m.branches[out.database].loaded {
			m.branches[out.database].open = false
		}
		if out.listed && m.databases == nil {
			m.serverOpen = false
		}
		if errors.Is(out.err, connection.ErrNeedSecret) {
			return m.prompt(out.request)
		}
		return nil
	}
	m.status = out.status
	if out.table != nil {
		table := m.branches[out.table.database].tables[out.table.object]
		table.columns, table.loaded = out.columns, true
	}
	if out.changed {
		selected, _ := m.selectedNode(m.treeRows())
		if m.form != nil && m.form.profile.ID == "" {
			selected.profile = len(out.profiles) - 1
		}
		m.profiles = out.profiles
		m.restoreSelection(treeNode{kind: connectionNode, profile: min(selected.profile, len(m.profiles)-1)})
		m.form = nil
	}
	if out.removed != "" && out.removed == m.active.ID {
		m.catalog, m.catalogRequests = nil, nil
		m.session, m.active, m.database, m.serverOpen = nil, connection.Profile{}, "", false
		m.databases, m.branches = nil, nil
		m.setResult("", nil)
	}
	if out.session != nil {
		m.form = nil
		return m.loadDatabases()
	}
	if out.listed || out.database != "" {
		node, _ := m.selectedNode(m.treeRows())
		if out.listed {
			m.databases = out.databases
			for database := range m.branches {
				if !slices.Contains(m.databases, database) {
					delete(m.branches, database)
				}
			}
		} else {
			m.branches[out.database].setObjects(out.objects, m.active.Provider == "postgres")
		}
		m.restoreSelection(node)
	}
	if out.hasResult {
		if out.documents != nil {
			m.setDocuments(out.documents)
		} else {
			m.setResult(out.result, out.columnsEnd)
		}
		m.recordSource = out.records
		if out.preview {
			return m.focus(resultsPanel)
		}
	}
	return nil
}

func (m *Model) shortcut(key string) (bool, tea.Cmd) {
	switch key {
	case "tab", "shift+tab":
		step := 1
		if key == "shift+tab" {
			step = -1
		}
		target := panel((int(m.panel) + step + 3) % 3)
		if target == sidebarPanel && m.explorerHidden {
			target = panel((int(target) + step + 3) % 3)
		}
		return true, m.focus(target)
	case "ctrl+e":
		m.explorerHidden = !m.explorerHidden
		m.resize(m.width, m.height)
		if m.explorerHidden && m.panel == sidebarPanel {
			if m.expandedPane == resultsPanel {
				return true, m.focus(resultsPanel)
			}
			return true, m.focus(editorPanel)
		}
		return true, nil
	case "ctrl+q", "ctrl+r":
		target := editorPanel
		if key == "ctrl+r" {
			target = resultsPanel
		}
		if m.expandedPane == target {
			m.expandedPane = sidebarPanel
		} else {
			m.expandedPane = target
		}
		if target == editorPanel && m.editing {
			m.resize(m.width, m.height)
			return true, nil
		}
		return true, m.focus(target)
	case "f5":
		return true, m.execute()
	case "f7":
		if len(m.resultLines) == 0 {
			m.status = "Run a query or preview with records first"
			return true, nil
		}
		if m.recordSource != nil && m.panel != resultsPanel {
			m.focus(resultsPanel)
		}
		return true, m.openRecordEditor()
	case "f6", "s":
		if key == "s" && m.editing {
			return false, nil
		}
		node, ok := m.selectedNode(m.treeRows())
		if ok && node.kind == columnNode {
			node = node.parent()
		}
		if !ok || node.kind != objectNode {
			m.status = "Select a table or collection first"
			return true, nil
		}
		limit := min(provider.DefaultRows, m.maxRows)
		m.useDatabase(node.database)
		query := objectQuery(m.active.Provider, node.object, limit)
		if key == "s" {
			m.editor.SetValue(query)
		}
		if _, ok := m.session.(provider.RecordPreviewer); ok {
			return true, m.runPreview(&recordSource{database: node.database, object: node.object, limit: limit}, false)
		}
		return true, m.runQuery(query, limit, true)
	}
	if m.editing {
		if key == "esc" {
			cmd := m.focus(editorPanel)
			m.visual = false
			return true, cmd
		}
		return false, nil
	}
	if m.panel == editorPanel {
		if m.visual {
			switch key {
			case "i", "e", "q", "r", "v", "esc", "h", "left", "l", "right", "j", "down", "k", "up", "shift+left", "shift+right", "shift+down", "shift+up":
			default:
				return true, nil
			}
		}
		switch key {
		case "i", "enter":
			return true, m.editQuery()
		case "a":
			if !m.visual {
				m.moveQueryCursor("right")
				return true, m.editQuery()
			}
		case "0", "$":
			if !m.visual {
				if key == "0" {
					m.editor.CursorStart()
				} else {
					m.editor.CursorEnd()
				}
			}
			return true, nil
		case "v":
			m.visual = !m.visual
			m.editor.ClearSelection()
			return true, nil
		case "esc":
			m.visual = false
			m.editor.ClearSelection()
			return true, nil
		case "h", "left", "l", "right", "j", "down", "k", "up", "shift+left", "shift+right", "shift+down", "shift+up":
			return true, m.moveQueryCursor(key)
		}
	}
	switch key {
	case "e":
		return true, m.focus(sidebarPanel)
	case "q":
		return true, m.focus(editorPanel)
	case "r":
		return true, m.focus(resultsPanel)
	}
	if m.panel == editorPanel {
		return true, nil
	}
	if m.panel == resultsPanel && len(m.resultLines) > 0 {
		switch key {
		case "pgup", "ctrl+p":
			m.changePage(-1)
			return true, nil
		case "pgdown", "ctrl+n":
			m.changePage(1)
			return true, nil
		case "p":
			m.togglePageSize()
			return true, nil
		case "ctrl+f":
			m.changePage(-m.page)
			return true, nil
		case "ctrl+l":
			m.changePage(m.pageCount() - 1 - m.page)
			return true, nil
		}
	}
	if m.panel == resultsPanel && len(m.resultColumns) > 0 && m.moveCell(key) {
		return true, nil
	}
	rows := m.treeRows()
	node, selected := m.selectedNode(rows)
	switch key {
	case "ctrl+g":
		return true, tea.Quit
	case "a":
		m.form = newForm(connection.Profile{})
		return true, m.focusForm()
	case "E", "d", "t":
		if !selected || node.kind != connectionNode {
			m.status = "Select a saved connection first"
			return true, nil
		}
		p := m.profiles[node.profile]
		switch key {
		case "E":
			m.form = newForm(p)
			return true, m.focusForm()
		case "d":
			m.dialog = "remove"
		case "t":
			return true, m.connect(connectRequest{profile: p, test: true})
		}
	case "R":
		if selected && m.session != nil && m.profiles[node.profile].ID == m.active.ID {
			if node.kind == connectionNode || node.kind == databasesNode {
				m.serverOpen = true
				m.databasesHidden = false
				return true, m.loadDatabases()
			}
			if node.kind == columnNode {
				node = node.parent()
				m.restoreSelection(node)
			}
			if node.kind == objectNode {
				if lister, ok := m.session.(provider.ColumnLister); ok && m.expanded(node) {
					return true, m.loadColumns(lister, node)
				}
			}
			if m.branches[node.database] != nil && m.branches[node.database].open {
				return true, m.loadObjects(node.database)
			}
			return true, m.toggleNode(node, true)
		}
	case "up", "k", "down", "j":
		if m.panel != sidebarPanel {
			return false, nil
		}
		if key == "up" || key == "k" {
			m.selected = max(0, m.selected-1)
		} else {
			m.selected = max(0, min(m.selected+1, len(rows)-1))
		}
		m.revealSelection(len(rows))
	case "enter", "space", "left", "right":
		if m.panel != sidebarPanel || !selected {
			return false, nil
		}
		open := m.expanded(node)
		if key == "left" {
			if open {
				return true, m.toggleNode(node, false)
			}
			m.restoreSelection(node.parent())
		} else if node.kind == columnNode {
			return true, nil
		} else if key == "right" && open {
			if m.selected+1 < len(rows) && rows[m.selected+1].parent() == node {
				m.selected++
				m.revealSelection(len(rows))
			}
		} else {
			return true, m.toggleNode(node, !open)
		}
	default:
		return false, nil
	}
	return true, nil
}

func (m *Model) focus(p panel) tea.Cmd {
	m.completion = nil
	m.panel = p
	m.editing = false
	m.visual = p == editorPanel
	m.editor.ClearSelection()
	m.editor.Blur()
	if p == sidebarPanel && m.explorerHidden {
		m.explorerHidden = false
	}
	if p != sidebarPanel && m.expandedPane != sidebarPanel && m.expandedPane != p {
		m.expandedPane = p
	}
	if m.width > 0 {
		m.resize(m.width, m.height)
	}
	if p == editorPanel {
		return m.editor.Focus()
	}
	return nil
}

func (m *Model) editQuery() tea.Cmd {
	if m.panel != editorPanel {
		m.focus(editorPanel)
	}
	m.visual = false
	m.editor.ClearSelection()
	m.editing = true
	return tea.Batch(m.editor.Focus(), m.loadCompletionCatalog())
}

func (m *Model) moveQueryCursor(key string) tea.Cmd {
	direction := strings.TrimPrefix(key, "shift+")
	var code rune
	switch direction {
	case "h", "left":
		code = tea.KeyLeft
	case "l", "right":
		code = tea.KeyRight
	case "j", "down":
		code = tea.KeyDown
	case "k", "up":
		code = tea.KeyUp
	}
	if strings.HasPrefix(key, "shift+") {
		m.visual = true
	}
	msg := tea.KeyPressMsg{Code: code}
	if m.visual {
		msg.Mod = tea.ModShift
	}
	var cmd tea.Cmd
	m.editor, cmd = m.editor.Update(msg)
	return cmd
}

func (m *Model) selectObject(object provider.Object) tea.Cmd {
	if strings.TrimSpace(m.editor.Value()) == "" {
		m.editor.SetValue(objectQuery(m.active.Provider, object, min(provider.DefaultRows, m.maxRows)))
	}
	m.focus(editorPanel)
	return m.editQuery()
}

func objectQuery(engine string, object provider.Object, limit int) string {
	if engine == "mongodb" {
		name, _ := json.Marshal(object.Name)
		return fmt.Sprintf("{\n  \"find\": %s,\n  \"limit\": %d\n}", name, limit)
	}
	schema := strings.ReplaceAll(object.Schema, `"`, `""`)
	name := strings.ReplaceAll(object.Name, `"`, `""`)
	return fmt.Sprintf(`SELECT * FROM "%s"."%s" LIMIT %d;`, schema, name, limit)
}

func (m *Model) execute() tea.Cmd {
	if m.session == nil {
		m.status = "Connect to a database first"
		return nil
	}
	if m.active.Provider == "mongodb" && m.database == "" {
		m.status = "Open a database in the sidebar first"
		return nil
	}
	text := strings.TrimSpace(m.editor.Value())
	if m.editor.HasSelection() {
		text = strings.TrimSpace(m.editor.SelectedText())
	} else if m.active.Provider == "postgres" {
		text = currentSQL(m.editor.Value(), m.queryCursor())
	}
	if text == "" {
		m.status = "Enter a query first"
		return nil
	}
	return m.runQuery(text, m.rows, false)
}

func (m *Model) runQuery(text string, limit int, preview bool) tea.Cmd {
	s := m.session
	q := provider.Query{Database: m.database, Text: text, MaxRows: limit}
	return m.loadResult(preview, &recordSource{query: &q}, false, func(ctx context.Context) (*provider.Result, error) {
		return s.Execute(ctx, q)
	})
}

func (m *Model) loadResult(preview bool, source *recordSource, saved bool, load func(context.Context) (*provider.Result, error)) tea.Cmd {
	label := "Running query"
	if saved {
		label = "Record saved; refreshing results"
	}
	return m.start(label, 30*time.Second, func(ctx context.Context) finished {
		started := time.Now()
		result, err := load(ctx)
		if err != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			if saved {
				err = fmt.Errorf("record saved; could not refresh results: %w", err)
			}
			return finished{err: err}
		}
		unit, count := "rows", len(result.Rows)
		if result.Documents != nil {
			unit, count = "documents", len(result.Documents)
		}
		status := fmt.Sprintf("%d %s in %s", count, unit, time.Since(started).Round(time.Millisecond))
		if result.Truncated {
			status += " shown (limit reached)"
		}
		if result.Message != "" {
			status = result.Message
		}
		out := finished{hasResult: true, status: status, preview: preview}
		if saved {
			out.status = "Record saved · " + out.status
		}
		if result.Edit != nil && source != nil {
			copy := *source
			copy.edit = result.Edit
			out.records = &copy
		}
		if result.Documents != nil {
			if out.records != nil {
				out.result, out.columnsEnd = renderResult(documentRows(result.Documents))
			} else {
				out.documents = renderDocuments(result.Documents)
			}
		} else {
			out.result, out.columnsEnd = renderResult(result)
		}
		return out
	})
}

func (m *Model) focusForm() tea.Cmd {
	for i := range m.form.inputs {
		m.form.inputs[i].SetWidth(max(10, min(78, m.width-4)-13))
	}
	return m.form.focus(0)
}

func (m *Model) prompt(req *connectRequest) tea.Cmd {
	input := textinput.New()
	input.EchoMode = textinput.EchoPassword
	m.form = &form{request: req, inputs: []textinput.Model{input}}
	return m.focusForm()
}

func (m *Model) updateForm(msg tea.KeyPressMsg) tea.Cmd {
	f := m.form
	switch msg.String() {
	case "esc":
		m.form = nil
		m.status = "Dialog closed"
		return nil
	case "tab", "down":
		return f.focus(f.field + 1)
	case "shift+tab", "up":
		return f.focus(f.field - 1)
	case "ctrl+u":
		if f.request == nil && f.field == uriField && f.profile.Endpoint != "" {
			f.profile.Endpoint, f.profile.SecretKind, f.profile.SecretRef = "", "", ""
			f.inputs[uriField].Placeholder = "optional; overrides fields except name"
			return f.focus(hostField)
		}
	case "enter", "f2":
		if f.request != nil {
			req, secret := *f.request, f.inputs[0].Value()
			req.secret = &secret
			m.form = nil
			return m.connect(req)
		}
		p, secret, err := f.read()
		if err != nil {
			m.status = err.Error()
			return nil
		}
		if msg.String() == "f2" {
			return m.connect(connectRequest{profile: p, secret: secret, test: true})
		}
		manager, profiles := m.manager, m.profiles
		return m.start("Saving profile", connection.ConnectTimeout, func(context.Context) finished {
			next, warning, err := manager.Save(profiles, p, secret)
			if warning == "" {
				warning = "Profile saved"
			}
			return finished{profiles: next, changed: err == nil, status: warning, err: err}
		})
	}
	var cmd tea.Cmd
	f.inputs[f.field], cmd = f.inputs[f.field].Update(msg)
	return cmd
}

func (m *Model) updateDialog(key string) tea.Cmd {
	dialog := m.dialog
	if key == "esc" || key == "?" || (dialog == "remove" && key == "n") {
		m.dialog = ""
	}
	if dialog != "remove" || key != "y" {
		return nil
	}
	m.dialog = ""
	node, ok := m.selectedNode(m.treeRows())
	if !ok || node.kind != connectionNode {
		return nil
	}
	manager, profiles, index, active, session := m.manager, m.profiles, node.profile, m.active.ID, m.session
	return m.start("Removing profile", connection.ConnectTimeout, func(context.Context) finished {
		next, err := manager.Remove(profiles, index)
		if err != nil {
			return finished{err: err}
		}
		id := profiles[index].ID
		if id == active {
			connection.Close(session)
		}
		return finished{profiles: next, changed: true, removed: id, status: "Local profile removed"}
	})
}
