package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	expanded  bool
	mode      recordMode
	pendingG  bool
	yank      string
}

type recordMode string

const (
	recordNormal recordMode = "Normal"
	recordInsert recordMode = "Insert"
	recordVisual recordMode = "Visual"
)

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

type recordButton struct {
	label string
	key   rune
}

const recordFooterRows = 3  // JSON validation, buttons, keyboard shortcuts
const recordConfirmRows = 3 // Record label, buttons, keyboard shortcuts

func (m *Model) recordButtons() []recordButton {
	if m.dialog == "save-record" {
		return []recordButton{{"Save", tea.KeyF2}, {"Back", tea.KeyEsc}}
	}
	resize := "Expand"
	if m.recordEdit.expanded {
		resize = "Shrink"
	}
	buttons := []recordButton{{"Review", tea.KeyF2}, {resize, tea.KeyF4}}
	if m.recordEdit.mode == recordNormal {
		return append(buttons, recordButton{"Insert", 'i'}, recordButton{"Close", tea.KeyEsc})
	}
	return append(buttons, recordButton{"Normal", tea.KeyEsc})
}

func (m *Model) recordButtonsView() string {
	var labels []string
	for _, button := range m.recordButtons() {
		labels = append(labels, accent.Render("["+button.label+"]"))
	}
	return strings.Join(labels, " ")
}

func (m *Model) clickRecordButton(pos tea.Mouse) tea.Cmd {
	x, y, _, height := m.recordEditorBounds()
	if m.dialog == "save-record" {
		x, y = m.popupOffset(recordConfirmRows)
		height = 0
	}
	if pos.Y != y+height+2 || pos.X <= x {
		return nil
	}
	column := pos.X - x - 1
	for _, button := range m.recordButtons() {
		width := len(button.label) + 2
		if column < width {
			return m.updateRecordEditor(tea.KeyPressMsg{Code: button.key})
		}
		column -= width
		if column == 0 { // space between buttons
			return nil
		}
		column--
	}
	return nil
}

func (m *Model) updateRecordMouse(msg tea.MouseMsg) tea.Cmd {
	if click, ok := msg.(tea.MouseClickMsg); ok && click.Button == tea.MouseLeft {
		if m.dialog == "save-record" {
			return m.clickRecordButton(click.Mouse())
		}
		_, y, _, height := m.recordEditorBounds()
		if click.Y == y+height+2 {
			return m.clickRecordButton(click.Mouse())
		}
	}
	if m.dialog != "record" {
		return nil
	}
	edit := m.recordEdit
	x, y, width, height := m.recordEditorBounds()
	pos := msg.Mouse()
	x, y = pos.X-x-1, pos.Y-y-1
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft && x >= 0 && x < width && y >= 0 && y < height {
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
			edit.pendingG = false
			if edit.input.HasSelection() {
				edit.mode = recordVisual
			} else if edit.mode == recordVisual {
				edit.mode = recordNormal
			}
		}
	case tea.MouseWheelMsg:
		if x >= 0 && x < width && y >= 0 && y < height {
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
	return nil
}

func (m *Model) recordEditorBounds() (x, y, width, height int) {
	if m.recordEdit.expanded {
		return 0, 0, max(1, m.width-2), max(1, m.height-recordFooterRows-3)
	}
	height = m.popupEditHeight()
	x, y = m.popupOffset(height + recordFooterRows)
	return x, y, m.popupWidth(), height
}

func (m *Model) resizeRecordEditor() {
	_, _, width, height := m.recordEditorBounds()
	m.recordEdit.input.SetWidth(width)
	m.recordEdit.input.SetHeight(height)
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
	m.recordEdit, m.dialog, m.status = &recordEditor{RecordEdit: edit, input: input, mode: recordNormal}, "record", ""
	return m.recordEdit.input.Focus()
}

func (m *Model) updateRecordEditor(msg tea.KeyPressMsg) tea.Cmd {
	edit := m.recordEdit
	key := msg.String()
	if key != "g" {
		edit.pendingG = false
	}
	switch key {
	case "esc":
		if m.dialog == "save-record" {
			m.dialog = "record"
		} else if edit.mode != recordNormal {
			edit.mode = recordNormal
			edit.input.ClearSelection()
		} else {
			m.recordEdit, m.dialog, m.status = nil, "", "Edit discarded"
		}
	case "f4":
		if m.dialog == "record" {
			edit.expanded = !edit.expanded
			m.resizeRecordEditor()
		}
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
			return edit.updateKey(msg)
		}
	}
	return nil
}

func (e *recordEditor) updateKey(msg tea.KeyPressMsg) tea.Cmd {
	if e.mode == recordInsert {
		return e.updateInput(msg)
	}

	var motion tea.KeyPressMsg
	switch msg.String() {
	case "h", "left":
		motion.Code = tea.KeyLeft
	case "j", "down":
		motion.Code = tea.KeyDown
	case "k", "up":
		motion.Code = tea.KeyUp
	case "l", "right":
		motion.Code = tea.KeyRight
	case "w":
		motion = tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModAlt}
	case "b":
		motion = tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModAlt}
	}
	if motion.Code != 0 {
		if e.mode == recordVisual {
			motion.Mod |= tea.ModShift
		}
		return e.updateInput(motion)
	}

	if e.mode == recordVisual {
		switch msg.String() {
		case "d", "x", "y":
			e.mode = recordNormal
			if e.input.HasSelection() {
				e.yank = e.input.SelectedText()
				if msg.String() != "y" {
					return e.updateInput(tea.KeyPressMsg{Code: tea.KeyDelete})
				}
			}
			e.input.ClearSelection()
		}
		return nil
	}

	switch msg.String() {
	case "a":
		e.mode = recordInsert
		if !e.atLineEnd() {
			return e.updateInput(tea.KeyPressMsg{Code: tea.KeyRight})
		}
	case "i":
		e.mode = recordInsert
	case "v":
		e.mode = recordVisual
	case "0", "home":
		return e.updateInput(tea.KeyPressMsg{Code: tea.KeyHome})
	case "$", "end":
		return e.updateInput(tea.KeyPressMsg{Code: tea.KeyEnd})
	case "g":
		e.pendingG = !e.pendingG
		if !e.pendingG {
			e.input.MoveToBegin()
		}
	case "G":
		e.input.MoveToEnd()
	case "x":
		if !e.atLineEnd() {
			cmd := e.updateInput(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
			e.yank = e.input.SelectedText()
			return tea.Batch(cmd, e.updateInput(tea.KeyPressMsg{Code: tea.KeyDelete}))
		}
	case "p":
		if e.yank != "" {
			var move tea.Cmd
			if !e.atLineEnd() {
				move = e.updateInput(tea.KeyPressMsg{Code: tea.KeyRight})
			}
			return tea.Batch(move, e.updateInput(tea.PasteMsg{Content: e.yank}))
		}
	case "pgup", "pgdown":
		return e.updateInput(msg)
	}
	return nil
}

func (e *recordEditor) atLineEnd() bool {
	end := e.input
	end.CursorEnd()
	return e.input.Column() == end.Column()
}

func (e *recordEditor) updateInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	e.input, cmd = e.input.Update(msg)
	return cmd
}
