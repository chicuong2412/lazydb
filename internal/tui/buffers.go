package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yourname/lazydb/internal/connection"
	"github.com/yourname/lazydb/internal/provider"
)

type workspaceBuffer struct {
	title, database     string
	profile             connection.Profile
	previewObject       *provider.Object
	panel, expandedPane panel
	editing, visual     bool
	editor              textarea.Model
	results             viewport.Model
	resultWidth         int
	resultColumns       []int
	resultHeader        string
	resultLines         []string
	page, pageSize      int
	cellRow, cellColumn int
	recordSource        *recordSource
	resultStatus        string
}

func (m *Model) addBuffer(title, database string, pane panel) *workspaceBuffer {
	b := &workspaceBuffer{
		title: title, profile: m.active, database: database, panel: pane,
		pageSize: 50, editor: textarea.New(), results: viewport.New(),
	}
	b.editor.Placeholder = "SQL or MongoDB Extended JSON"
	b.editor.CharLimit = 0
	b.editor.Prompt = " "
	b.editor.ShowLineNumbers = false
	b.editor.SetVirtualCursor(false)
	styles := b.editor.Styles()
	styles.Focused.Base = surface
	styles.Blurred.Base = surface
	styles.Focused.EndOfBuffer = surface
	styles.Blurred.EndOfBuffer = surface
	styles.Focused.CursorLine = surface.Background(lipgloss.Color("#504A46"))
	b.editor.SetStyles(styles)
	b.results.SetHorizontalStep(8)
	m.buffers = append(m.buffers, b)
	return b
}

func (m *Model) addQueryBuffer(database string, pane panel) *workspaceBuffer {
	m.nextQuery++
	return m.addBuffer(fmt.Sprintf("Query %d", m.nextQuery), database, pane)
}

func (m *Model) activateBuffer(b *workspaceBuffer) tea.Cmd {
	if m.gesture != nil && m.gesture.pane == editorPanel {
		m.editor.EndSelection()
	}
	m.editor.Blur()
	m.workspaceBuffer = b
	m.completion, m.gesture, m.hover = nil, nil, nil
	m.status = b.resultStatus
	if m.explorerHidden && b.panel == sidebarPanel {
		b.panel = editorPanel
		if b.resultsOnly() {
			b.panel = resultsPanel
		}
	}
	if m.width > 0 {
		m.resize(m.width, m.height)
	}
	if b.panel == editorPanel {
		return b.editor.Focus()
	}
	return nil
}

func (b *workspaceBuffer) resultsOnly() bool {
	return b.previewObject != nil || b.expandedPane == resultsPanel
}

func (m *Model) bufferConnected() bool {
	return m.session != nil && m.profile.ID == m.active.ID
}

func (m *Model) bindConnection() tea.Cmd {
	var target *workspaceBuffer
	for _, b := range m.buffers {
		// Editable results can hold callbacks into the old session.
		b.recordSource = nil
		if b.profile.ID == "" {
			b.profile, b.database = m.active, m.active.Database
		}
		if b.profile.ID == m.active.ID && target == nil {
			target = b
		}
	}
	if m.bufferConnected() {
		return nil
	}
	if target == nil {
		target = m.addQueryBuffer(m.active.Database, sidebarPanel)
	}
	return m.activateBuffer(target)
}

func (m *Model) newQueryDatabase() string {
	if m.panel == sidebarPanel {
		if node, ok := m.selectedNode(m.treeRows()); ok && node.database != "" {
			return node.database
		}
	}
	if m.bufferConnected() {
		return m.database
	}
	return m.active.Database
}

func (m *Model) bufferShortcut(key string) (bool, tea.Cmd) {
	switch key {
	case "ctrl+t":
		return true, m.openQueryBuffer()
	case "ctrl+left", "ctrl+pgup":
		return true, m.cycleBuffer(-1)
	case "ctrl+right", "ctrl+pgdown":
		return true, m.cycleBuffer(1)
	case "ctrl+w":
		return true, m.requestCloseBuffer(m.workspaceBuffer)
	}
	return false, nil
}

func (m *Model) openQueryBuffer() tea.Cmd {
	return m.activateBuffer(m.addQueryBuffer(m.newQueryDatabase(), editorPanel))
}

func (m *Model) cycleBuffer(delta int) tea.Cmd {
	if len(m.buffers) < 2 {
		return nil
	}
	i := slices.Index(m.buffers, m.workspaceBuffer)
	return m.activateBuffer(m.buffers[(i+delta+len(m.buffers))%len(m.buffers)])
}

func (m *Model) requestCloseBuffer(b *workspaceBuffer) tea.Cmd {
	if m.busy != "" {
		return nil
	}
	if strings.TrimSpace(b.editor.Value()) != "" {
		m.pendingClose = b
		m.dialog = "close-buffer"
		return nil
	}
	return m.closeBuffer(b)
}

func (m *Model) closeBuffer(b *workspaceBuffer) tea.Cmd {
	index := slices.Index(m.buffers, b)
	m.buffers = slices.Delete(m.buffers, index, index+1)
	if b != m.workspaceBuffer {
		return nil
	}
	if len(m.buffers) == 0 {
		return m.openQueryBuffer()
	}
	return m.activateBuffer(m.buffers[min(index, len(m.buffers)-1)])
}

func (m *Model) openPreview(node treeNode, limit int) tea.Cmd {
	for _, b := range m.buffers {
		if b.profile.ID == m.active.ID && b.database == node.database && b.previewObject != nil && *b.previewObject == node.object {
			return tea.Batch(m.activateBuffer(b), m.executePreview(node.object, limit))
		}
	}
	title := node.object.Name
	if node.object.Schema != "" {
		title = node.object.Schema + "." + title
	}
	b := m.addBuffer(title, node.database, resultsPanel)
	b.previewObject = &node.object
	return tea.Batch(m.activateBuffer(b), m.executePreview(node.object, limit))
}

func (m *Model) executePreview(object provider.Object, limit int) tea.Cmd {
	if _, ok := m.session.(provider.RecordPreviewer); ok {
		return m.runPreview(&recordSource{database: m.database, object: object, limit: limit}, false)
	}
	return m.runQuery(objectQuery(m.active.Provider, object, limit), limit, true)
}

const tabRow = 1
const tabClose = "× "
const tabAdd = " + "

type workspaceTab struct {
	label  string
	buffer *workspaceBuffer
	close  bool
}

// tabStrip is shared by rendering and mouse hit testing.
func (m *Model) tabStrip() []workspaceTab {
	width := m.rightWidth + 2
	available := max(1, width-2-len(tabAdd)) // reserve space for both overflow arrows and the add button
	closeWidth := ansi.StringWidth(tabClose)
	labels := make([]string, len(m.buffers))
	active := slices.Index(m.buffers, m.workspaceBuffer)
	used := 0
	for i, b := range m.buffers {
		label := b.title
		if b.database != "" {
			label += " · " + b.database
		}
		if m.runningBuffer == b {
			label = "… " + label
		}
		labels[i] = " " + ansi.Truncate(clean(label), min(25, max(1, available-2-closeWidth)), "…") + " "
		if i <= active {
			used += ansi.StringWidth(labels[i]) + closeWidth
		}
	}
	start := 0
	for start < active && used > available {
		used -= ansi.StringWidth(labels[start]) + closeWidth
		start++
	}
	tabs := make([]workspaceTab, 0, len(labels))
	if start > 0 {
		tabs = append(tabs, workspaceTab{label: "‹", buffer: m.buffers[start-1]})
	}
	for i := start; i < len(labels); i++ {
		w := ansi.StringWidth(labels[i]) + closeWidth
		if w > available && i > active {
			tabs = append(tabs, workspaceTab{label: "›", buffer: m.buffers[i]})
			break
		}
		tabs = append(tabs, workspaceTab{label: labels[i], buffer: m.buffers[i], close: true})
		available -= w
	}
	return append(tabs, workspaceTab{label: tabAdd})
}

func (m *Model) tabsView() string {
	var line strings.Builder
	for _, tab := range m.tabStrip() {
		style := muted
		if tab.buffer == nil {
			style = accent
		} else if tab.buffer == m.workspaceBuffer {
			style = focusStyle
		}
		label := tab.label
		if tab.close {
			label += tabClose
		}
		line.WriteString(style.Render(label))
	}
	return line.String()
}

func (m *Model) clickTab(x int) tea.Cmd {
	for _, tab := range m.tabStrip() {
		x -= ansi.StringWidth(tab.label)
		if x < 0 {
			if tab.buffer == nil {
				return m.openQueryBuffer()
			}
			if tab.buffer != m.workspaceBuffer {
				return m.activateBuffer(tab.buffer)
			}
			return nil
		}
		if tab.close {
			x -= ansi.StringWidth(tabClose)
			if x < 0 {
				return m.requestCloseBuffer(tab.buffer)
			}
		}
	}
	return nil
}
