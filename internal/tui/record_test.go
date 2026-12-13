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
	x, y := m.popupOffset(m.popupEditHeight() + 2)
	start := x + 1 + len(`{"name":"`)
	end := start + len("before")
	m.Update(tea.MouseClickMsg{X: start, Y: y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: end, Y: y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: end, Y: y + 1, Button: tea.MouseLeft})
	m.Update(tea.PasteMsg{Content: "after"})
	if m.recordEdit.input.Value() != draft {
		t.Fatalf("pasting must replace the selection inside the popup: %q", m.recordEdit.input.Value())
	}
	m.recordEdit.input.SetValue("{\n  \"name\": \"after\",\n}")
	_, invalid := m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	if invalid != nil || m.dialog != "record" || !strings.Contains(ansi.Strip(m.View().Content), "3:1 Remove the trailing comma") {
		t.Fatal("invalid JSON must show a located suggestion and block save review")
	}
	m.recordEdit.input.SetValue(draft)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	if cmd != nil || saved != "" || !strings.Contains(ansi.Strip(m.View().Content), "Save changes to one record?") {
		t.Fatal("first F2 must prompt for confirmation without writing")
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	m.Update(cmd())
	if saved != draft || m.status != "record changed" || m.recordEdit.input.Value() != saved {
		t.Fatal("failed save must retain draft and show error")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.recordEdit != nil || m.dialog != "" {
		t.Fatal("Esc must discard draft")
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
