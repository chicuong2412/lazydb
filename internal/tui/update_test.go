package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yourname/lazydb/internal/connection"
	"github.com/yourname/lazydb/internal/provider"
)

func TestSQLCompletion(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(60, 18)
	m.active.Provider = "postgres"
	m.focus(editorPanel)
	m.editQuery()
	m.editor.SetValue("SELECT 'é' fro")
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	if !strings.Contains(ansi.Strip(m.View().Content), "from · keyword") {
		t.Fatal("expected FROM in suggestions popup")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.editor.Value(); got != "SELECT 'é' from" {
		t.Fatalf("Enter should complete the keyword: %q", got)
	}
	for _, text := range []string{"-- SEL", "/* SEL", "'SEL", `"SEL`, "$tag$SEL", "column_SEL"} {
		if _, items := completionItems(text, len(text), nil); len(items) != 0 {
			t.Errorf("unexpected suggestions %v for %q", items, text)
		}
	}
	m.catalog = map[string][]catalogColumn{"": {{"public", "users", "name", "text"}, {"public", "users", "nickname", "text"}, {"public", "roles", "notes", "text"}}}
	draft := "SELECT u.n FROM public.users AS u"
	m.editor.SetValue(draft)
	m.editor.SetCursorColumn(len("SELECT u.n"))
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	if items := m.completion.items; len(items) != 2 || items[0].text != "name" || items[1].text != "nickname" {
		t.Fatalf("expected only matching alias columns: %v", items)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if got := m.editor.Value(); got != "SELECT u.nickname FROM public.users AS u" {
		t.Fatalf("Tab should accept the selected column: %q", got)
	}
	query := "SELECT * FROM us"
	if _, items := completionItems(query, len(query), m.catalog[""]); len(items) == 0 || items[0].text != "public.users" {
		t.Fatalf("expected matching qualified table: %v", items)
	}
}

func TestPostgresRunsStatementAtCursor(t *testing.T) {
	first := `SELECT 'é;', "one;two", $$a;b$$ /* outer; /* nested; */ done */;`
	second := `SELECT E'it\';s', 42;`
	draft := first + "\n" + second
	if got := currentSQL(draft, len(first)); got != first {
		t.Fatalf("cursor immediately after delimiter should run preceding statement: %q", got)
	}
	if got := currentSQL(draft, len(first)+5); got != second {
		t.Fatalf("expected current statement only: %q", got)
	}
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(90, 24)
	m.active.Provider = "postgres"
	session := &previewSession{}
	m.session = session
	m.editor.SetValue(draft)
	m.Update(m.execute()())
	if session.query.Text != second || m.editor.Value() != draft {
		t.Fatal("F5 should execute only the statement at the cursor and keep the draft")
	}
	if painted := highlightSQL("select 'x;' -- comment"); ansi.Strip(painted) != "select 'x;' -- comment" || !strings.Contains(painted, "214;146;214") || !strings.Contains(painted, "241;201;99") {
		t.Fatalf("expected SQL colors without changing visible text: %q", painted)
	}
}

func TestVisualQueryRunsSelection(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(90, 24)
	m.active.Provider = "postgres"
	session := &previewSession{}
	m.session = session
	m.editor.SetValue("SELECT 1;\nSELECT 2;")
	m.focus(editorPanel)
	if m.visual || m.editing {
		t.Fatal("focusing Query should start in Normal mode")
	}
	m.shortcut("v")
	for range len("SELECT 2;") {
		m.shortcut("h")
	}
	if !m.visual || m.editor.SelectedText() != "SELECT 2;" || m.View().Cursor == nil {
		t.Fatal("visual mode should extend selection and show the cursor")
	}
	for _, code := range []rune{tea.KeyBackspace, tea.KeyDelete, 'd', 'x'} {
		m.Update(tea.KeyPressMsg{Code: code, Text: string(code)})
	}
	m.Update(tea.PasteMsg{Content: "replacement"})
	if m.editor.Value() != "SELECT 1;\nSELECT 2;" || m.editor.SelectedText() != "SELECT 2;" || m.dialog != "" {
		t.Fatal("visual mode should keep the buffer and selection intact")
	}
	m.Update(m.execute()())
	if session.query.Text != "SELECT 2;" || !m.editor.HasSelection() {
		t.Fatal("F5 should execute and retain the selection")
	}
	m.shortcut("esc")
	x := m.rightOrigin() + 2
	y := 2 + tabRow
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.visual || m.editing {
		t.Fatal("clicking Query should start in Normal mode")
	}
	m.Update(tea.MouseMotionMsg{X: x + len("SELECT 1;"), Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: x + len("SELECT 1;"), Y: y, Button: tea.MouseLeft})
	if !m.visual || m.editor.SelectedText() != "SELECT 1;" {
		t.Fatalf("mouse drag should select first statement: %q", m.editor.SelectedText())
	}
	m.shortcut("i")
	if !m.editing || m.visual || m.editor.HasSelection() {
		t.Fatal("i should enter Insert mode without replacing the selection")
	}
}

func TestPaneFocusFitsTerminal(t *testing.T) {
	m := New(connection.Manager{}, []connection.Profile{{ID: "local", Name: "Local"}}, 100, 1000)
	m.resize(42, 15)
	m.form = newForm(connection.Profile{})
	m.finish(finished{changed: true, status: "Profile saved", profiles: append(m.profiles, connection.Profile{ID: "saved", Name: "Saved"})})
	for _, pane := range []string{"Explorer", "[q] Query", "[r] Results", "Explorer"} {
		view := ansi.Strip(m.View().Content)
		if !strings.Contains(view, "> "+pane) || !strings.Contains(view, "> ▸ Saved") {
			t.Fatalf("expected focused %s and selected profile:\n%s", pane, view)
		}
		if strings.Count(view, "\n")+1 != 15 || !strings.HasSuffix(view, "Profile saved") {
			t.Fatalf("status must fit on the last terminal row:\n%s", view)
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	}
}

func TestPaneShortcuts(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(60, 18)
	m.shortcut("q")
	m.shortcut("i")
	if handled, _ := m.shortcut("r"); handled || !m.editing {
		t.Fatal("pane letters must remain available for typing")
	}
	m.shortcut("esc")
	m.shortcut("ctrl+q")
	m.shortcut("ctrl+e")
	if m.rightOrigin() != 0 || strings.Contains(ansi.Strip(m.View().Content), "[r] Results") {
		t.Fatal("expanded Query should fill the screen when Explorer is hidden")
	}
	m.shortcut("r")
	if m.panel != resultsPanel || m.mousePane(tea.Mouse{X: 1, Y: 2}) != resultsPanel {
		t.Fatal("Results focus should reveal expanded Results and update touch targets")
	}
	m.shortcut("ctrl+r")
	m.shortcut("e")
	if view := ansi.Strip(m.View().Content); strings.Count(view, "\n")+1 != 18 || !strings.Contains(view, "> [e] Explorer") {
		t.Fatal("restoring split view and Explorer should fit the terminal")
	}
}

func TestHelpFitsAndReturnsToQuery(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(42, 15)
	m.focus(editorPanel)
	m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "close help") || strings.Count(view, "\n")+1 != 15 {
		t.Fatalf("help and its close hint must fit:\n%s", view)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.editQuery()
	m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	if m.dialog != "" || !m.editing || m.editor.Value() != "?" {
		t.Fatal("F1 should toggle help without changing the query draft or editing state")
	}
}

func TestWideResultsStayOnOneLine(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(42, 15)
	result := &provider.Result{
		Columns: []string{"id", "description"},
		Rows:    [][]any{{[16]byte{0x01, 0xa2, 0x10, 0xe7}, strings.Repeat("wide text ", 10)}},
	}
	content, columnsEnd := renderResult(result)
	if !strings.Contains(content, "01a210e7-0000-0000-0000-000000000000") {
		t.Fatalf("expected readable UUID in %q", content)
	}
	m.setResult(content, columnsEnd)
	view := ansi.Strip(m.View().Content)
	if strings.Count(view, "\n")+1 != 15 || !strings.Contains(view, "━") {
		t.Fatalf("expected full-height layout with horizontal scrollbar:\n%s", view)
	}
	m.results.ScrollRight(100)
	if !strings.Contains(ansi.Strip(m.results.View()), "wide text") {
		t.Fatal("expected to reach clipped columns by scrolling")
	}
}

type previewSession struct {
	provider.Session
	query provider.Query
}

func (s *previewSession) Execute(_ context.Context, q provider.Query) (*provider.Result, error) {
	s.query = q
	return &provider.Result{Message: "preview result"}, nil
}

type schemaSession struct{ provider.Session }

func (schemaSession) Execute(_ context.Context, q provider.Query) (*provider.Result, error) {
	if q.Database != "app" || q.Text != completionCatalog {
		return nil, fmt.Errorf("unexpected catalog query for %q", q.Database)
	}
	return &provider.Result{Rows: [][]any{{"public", "customers", "customer_id", "integer"}}}, nil
}

func TestCompletionLoadsCatalogInEditMode(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.active.Provider, m.database, m.session = "postgres", "app", schemaSession{}
	m.panel = editorPanel
	m.editor.SetValue("SELECT * FROM cus")
	cmd := m.editQuery()
	m.Update(cmd())
	if m.completion == nil || len(m.completion.items) == 0 || m.completion.items[0].text != "public.customers" {
		t.Fatal("table suggestions should appear after the active catalog loads without pressing F3")
	}
	for _, tc := range []struct{ draft, key, want string }{
		{"SELECT", " ", "customer_id"},
		{"SELECT ", "c", "customer_id"},
		{"SELECT * FROM customers WHERE", " ", "customer_id"},
		{"SELECT * FROM customers WHERE ", "c", "customer_id"},
	} {
		m.completion = nil
		m.editor.SetValue(tc.draft)
		m.Update(tea.KeyPressMsg{Code: rune(tc.key[0]), Text: tc.key})
		if m.completion == nil || len(m.completion.items) == 0 || m.completion.items[0].text != tc.want {
			t.Errorf("%q should suggest %s without picking a table first", tc.draft+tc.key, tc.want)
		}
	}
}

func TestPreview(t *testing.T) {
	for _, tc := range []struct {
		engine, query  string
		limit, maxRows int
	}{
		{"postgres", `SELECT * FROM "app"."user""data" LIMIT 100;`, 100, 1000},
		{"mongodb", "{\n  \"find\": \"user\\\"data\",\n  \"limit\": 50\n}", 50, 50},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			p := connection.Profile{ID: "server", Provider: tc.engine}
			m := New(connection.Manager{}, []connection.Profile{p}, 10, tc.maxRows)
			session := &previewSession{}
			m.session, m.active = session, p
			m.serverOpen, m.databases = true, []string{"app"}
			branch := &databaseBranch{open: true, schemaOpen: map[string]bool{"app": true}}
			branch.setObjects([]provider.Object{{Schema: "app", Name: `user"data`}}, tc.engine == "postgres")
			m.branches = map[string]*databaseBranch{"app": branch}
			m.editor.SetValue("existing draft")
			draft := m.workspaceBuffer
			if handled, cmd := m.shortcut("f6"); !handled || cmd != nil {
				t.Fatal("F6 should require a selected object")
			}
			m.selected = len(m.treeRows()) - 1
			handled, cmd := m.shortcut("f6")
			if !handled || cmd == nil {
				t.Fatal("F6 should execute a preview")
			}
			m.Update(cmd())
			if want := (provider.Query{Database: "app", Text: tc.query, MaxRows: tc.limit}); session.query != want {
				t.Fatalf("query = %+v; want %+v", session.query, want)
			}
			preview := m.workspaceBuffer
			if preview == draft || draft.editor.Value() != "existing draft" || m.panel != resultsPanel {
				t.Fatal("preview should focus results in a separate tab and preserve the draft")
			}
			_, reopen := m.shortcut("f6")
			m.Update(reopen())
			if m.workspaceBuffer != preview || len(m.buffers) != 2 {
				t.Fatal("previewing the same table should reuse its tab")
			}
			handled, cmd = m.shortcut("s")
			if !handled || cmd == nil || m.editor.Value() != tc.query || len(m.buffers) != 3 {
				t.Fatal("s should create a query tab and execute the generated query")
			}
			m.Update(cmd())
			if session.query.Text != m.editor.Value() {
				t.Fatal("s should execute the same query it puts in Query")
			}
		})
	}
}

func TestQueryTabsKeepDraftsAndRouteBackgroundResults(t *testing.T) {
	profile := connection.Profile{ID: "server", Name: "Server", Provider: "postgres", Database: "app"}
	m := New(connection.Manager{}, []connection.Profile{profile}, 100, 1000)
	m.resize(42, 15)
	m.active, m.profile, m.database = profile, profile, profile.Database
	session := &editableQuerySession{value: "from app"}
	m.session = session
	m.focus(editorPanel)
	m.editor.SetValue("SELECT * FROM users;")
	m.shortcut("v")
	m.moveQueryCursor("left")
	first, selection := m.workspaceBuffer, m.editor.SelectedText()
	_, run := m.Update(tea.KeyPressMsg{Code: tea.KeyF5})
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	second := m.workspaceBuffer
	if first == second || m.database != "app" || m.editor.Value() != "" || m.visual || m.editing {
		t.Fatal("Ctrl+T must open a blank tab in Normal mode for the same database while a query is running")
	}
	m.editor.SetValue("draft in tab two")
	m.Update(run())
	if m.workspaceBuffer != second || len(m.resultLines) != 0 || session.queries[0].Database != "app" {
		t.Fatal("background query must keep its target and leave the visible tab alone")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModCtrl})
	if m.workspaceBuffer != first || m.editor.SelectedText() != selection ||
		len(m.resultLines) != 1 || !strings.Contains(m.resultLines[0], "from app") {
		t.Fatal("previous tab must restore the selection and show its own query result")
	}
	if view := m.View(); strings.Count(view.Content, "\n")+1 != m.height ||
		view.Cursor == nil || view.Cursor.Position.Y != 3 {
		t.Fatal("tabs must fit the terminal and offset the editor cursor")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl})
	if m.workspaceBuffer != second || m.editor.Value() != "draft in tab two" {
		t.Fatal("next tab must restore the second draft")
	}
	m.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.workspaceBuffer != second || len(m.buffers) != 2 {
		t.Fatal("canceling close must keep the draft")
	}
	m.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if m.workspaceBuffer != first || len(m.buffers) != 1 {
		t.Fatal("confirming close must return to the remaining tab")
	}
}

func TestClickTabCloseKeepsOtherTabActive(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(100, 20)
	first := m.workspaceBuffer
	first.editor.SetValue("draft")
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	second := m.workspaceBuffer
	clickFirstClose := func() {
		x := m.rightOrigin() + ansi.StringWidth(m.tabStrip()[0].label)
		m.Update(tea.MouseClickMsg{X: x, Y: tabRow, Button: tea.MouseLeft})
	}
	clickFirstClose()
	if m.pendingClose != first || m.workspaceBuffer != second || len(m.buffers) != 2 {
		t.Fatal("clicking an inactive tab's close button must ask before discarding its draft")
	}
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if len(m.buffers) != 1 || m.workspaceBuffer != second {
		t.Fatal("closing an inactive tab must keep the current tab active")
	}
	clickFirstClose()
	if len(m.buffers) != 1 || m.workspaceBuffer == second {
		t.Fatal("closing the last tab must replace it with a blank query")
	}
}

func TestQueryPaddingUsesPaneBackground(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(100, 35)
	lines := strings.Split(m.queryView(), "\n")
	if len(lines) < 2 || lines[1] != "" {
		t.Fatal("blank textarea rows should be painted by the pane, without nested ANSI resets")
	}
}

func TestQueryUsesSingleTerminalCursor(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(80, 20)
	m.editor.SetValue("SELECT 1;")
	m.editQuery()
	view := m.View()
	if view.Cursor == nil || view.Cursor.Position.X != m.rightOrigin()+2+len("SELECT 1;") || view.Cursor.Position.Y != 2+tabRow {
		t.Fatalf("expected terminal cursor at end of first query line: %+v", view.Cursor)
	}
	if strings.Contains(view.Content, "\x1b[7m") {
		t.Fatal("query cursor must not emit reverse video into pane padding")
	}
	m.focus(resultsPanel)
	if m.View().Cursor != nil {
		t.Fatal("cursor should be hidden outside insert mode")
	}
}

func TestPaneBackgroundSurvivesNestedStyles(t *testing.T) {
	line := muted.Render("├─") + "table" + focusStyle.Render(" selected")
	painted := paintPaneRow(line, 24)
	if !strings.Contains(painted, paneColors+"table") || !strings.HasSuffix(painted, paneColors+strings.Repeat(" ", 8)+ansi.ResetStyle) {
		t.Fatalf("pane colors should resume after guides and selected text: %q", painted)
	}
}

type browseSession struct {
	provider.Session
	lists, loads, descriptions int
}

func (s *browseSession) ListColumns(_ context.Context, database string, object provider.Object) ([]provider.Column, error) {
	s.descriptions++
	if database != "other" || object.Name != "other_users" {
		return nil, nil
	}
	return []provider.Column{{Name: "id", Type: "uuid"}}, nil
}

func (s *browseSession) ListDatabases(context.Context) ([]string, error) {
	s.lists++
	return []string{"app", "other"}, nil
}

func (s *browseSession) ListObjects(_ context.Context, database string) ([]provider.Object, error) {
	s.loads++
	return []provider.Object{{Schema: "public", Name: database + "_users"}}, nil
}

func TestSidebarLoadsOnExpansion(t *testing.T) {
	p := connection.Profile{ID: "server", Name: "Server", Provider: "postgres", Database: "app"}
	m := New(connection.Manager{}, []connection.Profile{p}, 100, 1000)
	m.resize(42, 15)
	s := &browseSession{}
	m.Update(m.finish(finished{session: s, request: &connectRequest{profile: p}})())
	if s.lists != 1 || s.loads != 0 || len(m.treeRows()) != 4 {
		t.Fatal("connecting should only list databases")
	}
	click := func(y int) {
		t.Helper()
		m.Update(tea.MouseClickMsg{X: 3, Y: y, Button: tea.MouseLeft})
		_, cmd := m.Update(tea.MouseReleaseMsg{X: 3, Y: y, Button: tea.MouseLeft})
		if cmd != nil {
			m.Update(cmd())
		}
	}
	click(5) // other
	if m.database != "app" || s.loads != 1 || len(m.treeRows()) != 6 || s.descriptions != 0 {
		t.Fatal("opening a database should load its objects without retargeting the query tab")
	}
	tabs := ansi.Strip(m.tabsView())
	add := strings.LastIndex(tabs, "+")
	if add < 0 {
		t.Fatal("the tab bar should show an add button")
	}
	m.Update(tea.MouseClickMsg{X: m.rightOrigin() + ansi.StringWidth(tabs[:add]), Y: tabRow, Button: tea.MouseLeft})
	if m.database != "other" {
		t.Fatal("opening a new query from Explorer should target the selected database")
	}
	m.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	click(7) // public
	if len(m.treeRows()) != 7 || m.treeRows()[6].object.Name != "other_users" {
		t.Fatal("opening a schema should reveal its objects")
	}
	click(8) // other_users
	if rows := m.treeRows(); len(rows) != 8 || rows[7].column.Type != "uuid" || s.descriptions != 1 {
		t.Fatal("opening a table should fetch its columns and types")
	}
	click(8)
	click(8)
	if s.descriptions != 1 || len(m.treeRows()) != 8 {
		t.Fatal("reopening a table should use cached columns")
	}
	click(2) // server
	if len(m.treeRows()) != 1 {
		t.Fatal("closing the connection branch should hide all descendants")
	}
	click(2)
	if len(m.treeRows()) != 8 || s.lists != 1 || s.loads != 1 {
		t.Fatal("reopening should use cached branches")
	}
}

func TestTouchScroll(t *testing.T) {
	m := New(connection.Manager{}, make([]connection.Profile, 20), 100, 1000)
	m.resize(42, 15)
	m.Update(tea.MouseClickMsg{X: 3, Y: 7, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 3, Y: 4, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 3, Y: 4, Button: tea.MouseLeft})
	if m.sideOffset != 3 || m.selected != 0 {
		t.Fatal("sidebar swipe should scroll without selecting a row")
	}
	m.Update(tea.MouseClickMsg{X: m.sideWidth, Y: m.height - 4, Button: tea.MouseLeft})
	if m.sideOffset != 10 {
		t.Fatal("tapping the bottom of the sidebar track should jump to the end")
	}
	m.setResult(strings.Repeat(strings.Repeat("x", 80)+"\n", 10), nil)
	x, y := m.width-2, m.height-5
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.results.XOffset() != 80-m.rightWidth {
		t.Fatal("tapping the right edge of the results track should show the last columns")
	}
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseWheelMsg{X: x, Y: y - 1, Button: tea.MouseWheelDown})
	if m.results.YOffset() != 3 {
		t.Fatal("wheel events over results should scroll results vertically")
	}
}

func TestExplorerHoverDoesNotChangeSelection(t *testing.T) {
	profiles := []connection.Profile{{ID: "a", Name: "First"}, {ID: "b", Name: "Second"}}
	m := New(connection.Manager{}, profiles, 100, 1000)
	m.resize(80, 20)
	m.focus(resultsPanel)
	m.Update(tea.MouseMotionMsg{X: 4, Y: 3})
	rows := strings.Split(m.sidebar(m.treeRows()), "\n")
	if !strings.Contains(rows[1], "67;84;78") || strings.Contains(rows[0], "67;84;78") || m.selected != 0 || m.panel != resultsPanel {
		t.Fatal("only the hovered row should change color, without changing selection or focus")
	}
	m.Update(tea.MouseMotionMsg{X: m.rightOrigin() + 2, Y: 3})
	if strings.Contains(m.sidebar(m.treeRows()), "67;84;78") {
		t.Fatal("highlight should clear when the pointer leaves Explorer")
	}
}

func TestResultPaging(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(42, 15)
	m.focus(resultsPanel)
	documents := make([]string, 125)
	for i := range documents {
		documents[i] = fmt.Sprintf("{\n  \"id\": %d\n}", i)
	}
	m.setDocuments(documents)
	if m.pageCount() != 3 || strings.Contains(m.results.GetContent(), documents[50]) {
		t.Fatal("first page should contain only 50 documents")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.page != 1 || !strings.HasPrefix(m.results.GetContent(), documents[50]) {
		t.Fatal("Page Down should advance by whole documents")
	}
	tap := func(x int) {
		m.Update(tea.MouseClickMsg{X: x, Y: m.height - 4, Button: tea.MouseLeft})
		m.Update(tea.MouseReleaseMsg{X: x, Y: m.height - 4, Button: tea.MouseLeft})
	}
	tap(m.sideWidth + 7)
	if m.page != 2 || !strings.HasPrefix(m.results.GetContent(), documents[100]) {
		t.Fatal("tapping next should open the final partial page")
	}
	tap(m.sideWidth + 11)
	if m.pageSize != 100 || m.pageCount() != 2 || m.page != 1 {
		t.Fatal("tapping the size should switch to 100 and keep the current items in view")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if m.page != 0 {
		t.Fatal("Page Up should go to the previous page")
	}
}

func TestResultsFollowSelectedCell(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(42, 15)
	m.focus(resultsPanel)
	result := &provider.Result{Columns: []string{"id", "description"}}
	for range 8 {
		result.Rows = append(result.Rows, []any{"first", strings.Repeat("界", 24)})
	}
	m.setResult(renderResult(result))
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.cellRow != 2 || m.results.YOffset() != 0 {
		t.Fatal("moving within the visible rows should leave the viewport in place")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if m.cellColumn != 1 || m.results.XOffset() != 8 {
		t.Fatal("moving right should reveal the selected column")
	}
	if view := m.resultView(); !strings.Contains(view, "245;196;81") {
		t.Fatalf("expected a highlighted cell: %q", view)
	}
	for range 8 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if m.cellRow != 8 || m.results.YOffset() != 8-m.resultsHeight+1 {
		t.Fatal("moving down should follow the selection and stop at the last row")
	}
	m.setResult(renderResult(result))
	m.tapResultCell(tea.Mouse{X: m.sideWidth + 3, Y: m.resultsTop() + 3})
	if m.cellRow != 2 || m.cellColumn != 0 {
		t.Fatal("tapping a visible data cell should select it")
	}
}
