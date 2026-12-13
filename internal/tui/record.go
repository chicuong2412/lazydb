package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/yourname/lazydb/internal/provider"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type recordSource struct {
	database string
	object   provider.Object
	limit    int
	query    *provider.Query
	edit     func(row int) (provider.RecordEdit, error)
}

type recordEditor struct {
	provider.RecordEdit
	input     textarea.Model
	selecting bool
}

func recordSyntax(draft string) string {
	var object struct{}
	err := json.Unmarshal([]byte(draft), &object)
	if syntax, ok := errors.AsType[*json.SyntaxError](err); ok {
		before := draft[:max(0, min(len(draft), int(syntax.Offset)-1))]
		line := strings.Count(before, "\n") + 1
		column := utf8.RuneCountInString(before[strings.LastIndexByte(before, '\n')+1:]) + 1
		hint := syntax.Error()
		switch {
		case strings.Contains(hint, "looking for beginning of object key string"):
			if before != draft && draft[len(before)] == '}' {
				hint = "Remove the trailing comma"
			} else {
				hint = "Use double quotes around the key"
			}
		case strings.Contains(hint, "after object key:value pair"):
			hint = `Expected ',' or '}'`
		case strings.Contains(hint, "after object key"):
			hint = `Expected ':' after the key`
		case strings.Contains(hint, "after array element"):
			hint = `Expected ',' or ']'`
		case hint == "unexpected end of JSON input":
			line = strings.Count(draft, "\n") + 1
			column = utf8.RuneCountInString(draft[strings.LastIndexByte(draft, '\n')+1:]) + 1
			hint = "Incomplete JSON; finish the value or close it"
		}
		return fmt.Sprintf("%d:%d %s", line, column, hint)
	}
	if err != nil || !strings.HasPrefix(strings.TrimSpace(draft), "{") {
		return "Expected one JSON object: {...}"
	}
	return ""
}

func (m *Model) updateRecordMouse(msg tea.MouseMsg) {
	edit := m.recordEdit
	x, y := m.popupOffset(m.popupEditHeight() + 2)
	pos := msg.Mouse()
	x, y = pos.X-x-1, pos.Y-y-1
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft && x >= 0 && x < m.popupWidth() && y >= 0 && y < m.popupEditHeight() {
			edit.input.BeginSelection(x, y)
			edit.selecting = true
		}
	case tea.MouseMotionMsg:
		if edit.selecting {
			edit.input.ExtendSelection(x, y)
		}
	case tea.MouseReleaseMsg:
		if edit.selecting && msg.Button == tea.MouseLeft {
			edit.input.EndSelection()
			edit.selecting = false
		}
	case tea.MouseWheelMsg:
		if x >= 0 && x < m.popupWidth() && y >= 0 && y < m.popupEditHeight() {
			for range 3 {
				switch msg.Button {
				case tea.MouseWheelUp:
					edit.input.CursorUp()
				case tea.MouseWheelDown:
					edit.input.CursorDown()
				}
			}
		}
	}
}

type recordDraft struct {
	text string
	err  error
}

func (m *Model) runPreview(source *recordSource, saved bool) tea.Cmd {
	if source.query != nil {
		s := m.session
		return m.loadResult(true, source, saved, func(ctx context.Context) (*provider.Result, error) {
			return s.Execute(ctx, *source.query)
		})
	}
	s := m.session.(provider.RecordPreviewer)
	return m.loadResult(true, source, saved, func(ctx context.Context) (*provider.Result, error) {
		return s.Preview(ctx, source.database, source.object, source.limit)
	})
}

func documentRows(documents []map[string]any) *provider.Result {
	result := &provider.Result{Columns: []string{"_id", "Document"}}
	for _, document := range documents {
		text, err := bson.MarshalExtJSON(document, false, false)
		if err != nil {
			text = []byte("Unable to render document")
		}
		result.Rows = append(result.Rows, []any{document["_id"], string(text)})
	}
	return result
}

func (m *Model) openRecordEditor() tea.Cmd {
	source := m.recordSource
	if source == nil {
		m.status = "F7 needs a single-table SELECT *, a full find result, or an F6 preview"
		return nil
	}
	row := m.page*m.pageSize + m.cellRow - 1
	if row < 0 || row >= len(m.resultLines) {
		return nil
	}
	edit, err := source.edit(row)
	if err != nil {
		m.status = err.Error()
		return nil
	}
	input := textarea.New()
	input.CharLimit, input.MaxHeight, input.MaxWidth = 0, 0, 0
	input.Prompt, input.ShowLineNumbers = "", false
	input.SetVirtualCursor(false)
	input.SetWidth(m.popupWidth())
	input.SetHeight(m.popupEditHeight())
	input.SetValue(edit.Text)
	if input.Value() != edit.Text {
		m.status = "Record contains text the editor cannot preserve"
		return nil
	}
	input.MoveToBegin()
	m.recordEdit, m.dialog, m.status = &recordEditor{RecordEdit: edit, input: input}, "record", ""
	return m.recordEdit.input.Focus()
}

func (m *Model) launchRecordEditor() tea.Cmd {
	edit := m.recordEdit
	editor := "vim"
	if m.RecordEditor != nil {
		var err error
		editor, err = m.RecordEditor()
		if err != nil {
			m.status = err.Error()
			return nil
		}
	}
	cmd, err := externalRecordEditor(editor, edit.input.Value())
	if err != nil {
		m.finishRecordDraft(recordDraft{err: err})
		return nil
	}
	m.dialog, m.status = "external-editor", ""
	return cmd
}

func externalRecordEditor(editor, draft string) (tea.Cmd, error) {
	path, err := exec.LookPath(editor)
	if err != nil {
		return nil, fmt.Errorf("install %s or choose another editor in config.yml", editor)
	}
	dir, err := os.MkdirTemp("", "lazydb-edit-")
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "record.json")
	if err := os.WriteFile(file, []byte(draft+"\n"), 0600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	args := []string{"-I"}
	if editor == "vim" {
		args = []string{"-u", "NONE", "-i", "NONE", "-n"}
	}
	return tea.ExecProcess(exec.Command(path, append(args, file)...), func(err error) tea.Msg {
		defer os.RemoveAll(dir)
		if err != nil {
			return recordDraft{err: errors.New("editor exited unsuccessfully")}
		}
		data, err := os.ReadFile(file)
		return recordDraft{text: strings.TrimSpace(string(data)), err: err}
	}), nil
}

func (m *Model) finishRecordDraft(out recordDraft) {
	if m.recordEdit == nil {
		return
	}
	m.dialog = "record"
	if out.err != nil {
		m.status = out.err.Error()
		return
	}
	input := m.recordEdit.input
	input.SetValue(out.text)
	if input.Value() != out.text {
		m.status = "Updated draft contains text the popup cannot preserve"
		return
	}
	input.MoveToBegin()
	m.recordEdit.input, m.status = input, ""
}

func (m *Model) updateRecordEditor(msg tea.KeyPressMsg) tea.Cmd {
	if m.dialog == "external-editor" {
		return nil
	}
	edit := m.recordEdit
	switch msg.String() {
	case "esc":
		if m.dialog == "save-record" {
			m.dialog = "record"
		} else {
			m.recordEdit, m.dialog, m.status = nil, "", "Edit discarded"
		}
	case "f4":
		return m.launchRecordEditor()
	case "f2":
		draft := edit.input.Value()
		if hint := recordSyntax(draft); hint != "" {
			m.status = "Fix JSON syntax before saving"
			return nil
		}
		if strings.TrimSpace(draft) == edit.Text {
			m.status = "No changes to save"
			return nil
		}
		if m.dialog == "record" {
			m.dialog, m.status = "save-record", ""
			return nil
		}
		m.dialog = "record"
		return m.start("Saving record", 30*time.Second, func(ctx context.Context) finished {
			if err := edit.Save(ctx, draft); err != nil {
				if ctx.Err() != nil {
					err = fmt.Errorf("save interrupted; refresh preview to verify outcome: %w", err)
				}
				return finished{err: err}
			}
			return finished{saved: true}
		})
	default:
		if m.dialog == "record" {
			var cmd tea.Cmd
			edit.input, cmd = edit.input.Update(msg)
			return cmd
		}
	}
	return nil
}
