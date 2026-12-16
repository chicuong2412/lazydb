package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yourname/lazydb/internal/connection"
	"github.com/yourname/lazydb/internal/provider"
)

func TestRecordDraftRequiresConfirmation(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(42, 15)
	var saved string
	edit := provider.RecordEdit{Label: `"public"."items"`, Text: `{"name":"before","id":"1"}`, Save: func(_ context.Context, text string) error {
		saved = text
		return errors.New("record changed")
	}}
	m.setResult("name\nbefore", []int{6})
	m.recordSource = &recordSource{edit: func(int) (provider.RecordEdit, error) { return edit, nil }}
	m.openRecordEditor()
	if m.recordEdit == nil || m.recordEdit.input.Value() != edit.Text || m.View().Cursor == nil {
		t.Fatal("opening a record must show the whole JSON draft and cursor")
	}
	draft := `{"name":"after","id":"1"}`
	x, y, _, _ := m.recordEditorBounds()
	start := x + 1 + len(`{"name":"`)
	end := start + len("before")
	m.Update(tea.MouseClickMsg{X: start, Y: y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: end, Y: y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: end, Y: y + 1, Button: tea.MouseLeft})
	m.Update(tea.PasteMsg{Content: "after"})
	if m.recordEdit.input.Value() != draft {
		t.Fatalf("pasting must replace the selection inside the popup: %q", m.recordEdit.input.Value())
	}
	tap := func(label string) tea.Cmd {
		t.Helper()
		for row, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if column := strings.Index(line, "["+label+"]"); column >= 0 {
				_, cmd := m.Update(tea.MouseClickMsg{X: ansi.StringWidth(line[:column]), Y: row, Button: tea.MouseLeft})
				return cmd
			}
		}
		t.Fatalf("missing button %q", label)
		return nil
	}
	for _, button := range []string{"Expand", "Shrink"} {
		cmd := tap(button)
		view := m.View()
		content := ansi.Strip(view.Content)
		expanded := button == "Expand"
		if cmd != nil || m.dialog != "record" || m.recordEdit.expanded != expanded ||
			m.recordEdit.input.Value() != draft || view.Cursor == nil {
			t.Fatal("the resize button must keep the embedded editor open with the same draft")
		}
		if expanded && strings.Count(view.Content, "\n")+1 != m.height {
			t.Fatal("expanded editor must fill the terminal")
		}
		if !strings.Contains(content, "F2: review  F4: ") || !strings.Contains(content, "Esc: close") {
			t.Fatal("the editor should show keyboard shortcuts next to the buttons")
		}
	}
	m.recordEdit.input.SetValue("{\n  \"name\": \"after\",\n}")
	invalid := tap("Review")
	if invalid != nil || m.dialog != "record" || !strings.Contains(ansi.Strip(m.View().Content), "3:1 Remove the trailing comma") {
		t.Fatal("invalid JSON must show a located suggestion and block save review")
	}
	m.recordEdit.input.SetValue(draft)
	cmd := tap("Review")
	if cmd != nil || saved != "" || !strings.Contains(ansi.Strip(m.View().Content), "Save changes to one record?") {
		t.Fatal("Review must prompt for confirmation without writing")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "F2: save  Esc: back") {
		t.Fatal("the confirmation should show the save and back shortcuts")
	}
	if cmd := tap("Back"); cmd != nil || m.dialog != "record" || m.recordEdit.input.Value() != draft {
		t.Fatal("Back must return to the draft without writing")
	}
	tap("Review")
	cmd = tap("Save")
	if cmd == nil {
		t.Fatal("Save must start the write")
	}
	m.Update(cmd())
	if saved != draft || m.status != "record changed" || m.recordEdit.input.Value() != saved {
		t.Fatal("failed save must retain draft and show error")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.recordEdit != nil || m.dialog != "" {
		t.Fatal("Esc must discard draft")
	}
}

func TestTapEditSelectedResult(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.session = &editableQuerySession{}
	m.resize(42, 15)
	m.setResult("name\nfirst\nsecond", []int{6})
	row := -1
	m.recordSource = &recordSource{edit: func(selected int) (provider.RecordEdit, error) {
		row = selected
		return provider.RecordEdit{Text: `{"name":"second"}`}, nil
	}}
	tap := func(x, y int) {
		m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	}
	tap(m.rightOrigin()+1, m.resultsTop()+3)
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	pager := lines[m.height-4]
	button := strings.Index(pager, editResultButton)
	if button < 0 {
		t.Fatal("editable results should show an Edit button in the pager")
	}
	tap(ansi.StringWidth(pager[:button]), m.height-4)
	if m.dialog != "record" || row != 1 || m.recordEdit.input.Value() != `{"name":"second"}` {
		t.Fatal("the Edit button must open the selected row")
	}
}

func TestRecordEditorVimKeys(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	m.resize(65, 20)
	original := `{"n":"ab"}`
	m.setResult("n\nab", []int{1})
	m.recordSource = &recordSource{edit: func(int) (provider.RecordEdit, error) {
		return provider.RecordEdit{Text: original}, nil
	}}
	m.openRecordEditor()
	press := func(keys string) {
		for _, key := range keys {
			m.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
		}
	}
	edit := m.recordEdit
	press("llllll")
	if edit.mode != recordNormal || edit.input.Value() != original || edit.input.Column() != 6 {
		t.Fatal("record editor should open in Normal mode and navigate without typing")
	}
	press("vl")
	if edit.mode != recordVisual || edit.input.SelectedText() != "a" {
		t.Fatal("Visual mode should extend the selection")
	}
	press("dp")
	if edit.mode != recordNormal || edit.input.Value() != `{"n":"ba"}` {
		t.Fatalf("expected delete and paste to reorder the value, got %q", edit.input.Value())
	}
	press("ic")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if edit.mode != recordNormal || edit.input.Value() != `{"n":"bac"}` || m.dialog != "record" {
		t.Fatal("Esc from Insert mode must keep the draft open and return to Normal mode")
	}
	press("Ggg")
	if edit.input.Column() != 0 {
		t.Fatal("gg must return to the beginning of the draft")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.recordEdit != nil {
		t.Fatal("Esc in Normal mode should close the editor")
	}
}

type editableQuerySession struct {
	provider.Session
	queries []provider.Query
	value   string
}

func (s *editableQuerySession) Execute(_ context.Context, q provider.Query) (*provider.Result, error) {
	s.queries = append(s.queries, q)
	return &provider.Result{Columns: []string{"name"}, Rows: [][]any{{s.value}}, Edit: func(int) (provider.RecordEdit, error) {
		return provider.RecordEdit{Text: `{"name":"before"}`, Save: func(_ context.Context, _ string) error {
			s.value = "after"
			return nil
		}}, nil
	}}, nil
}

func TestEditQueryResultRerunsOriginalFilter(t *testing.T) {
	m := New(connection.Manager{}, nil, 100, 1000)
	session := &editableQuerySession{value: "before"}
	m.session, m.database = session, "app"
	m.panel = editorPanel
	query := `SELECT * FROM users WHERE id = 42 ORDER BY name LIMIT 1;`
	m.Update(m.runQuery(query, 100, false)())
	m.Update(tea.KeyPressMsg{Code: tea.KeyF7})
	if m.recordEdit == nil {
		t.Fatal("F7 should open the existing query result without a preview")
	}
	m.recordEdit.input.SetValue(`{"name":"after"}`)
	m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	_, save := m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	_, refresh := m.Update(save())
	m.Update(refresh())
	if len(session.queries) != 2 || session.queries[0] != session.queries[1] || !strings.Contains(m.resultLines[0], "after") {
		t.Fatalf("refresh must keep the original query and display changes: %v, %v", session.queries, m.resultLines)
	}
}
