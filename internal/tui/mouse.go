package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/yourname/lazydb/internal/provider"
)

type scrollGesture struct {
	pane         panel
	x, y         int
	track, moved bool
}

func (m *Model) updateMouse(msg tea.MouseMsg) tea.Cmd {
	if m.recordEdit != nil && m.busy == "" && m.width >= 42 && m.height >= 15 {
		return m.updateRecordMouse(msg)
	}
	if m.width >= 42 && m.height >= 15 && m.form == nil && m.dialog == "" &&
		(m.busy == "" || m.runningBuffer != nil) {
		if click, ok := msg.(tea.MouseClickMsg); ok && click.Button == tea.MouseLeft && click.Y == tabRow && click.X >= m.rightOrigin() {
			return m.clickTab(click.X - m.rightOrigin())
		}
	}
	if m.width < 42 || m.height < 15 || m.form != nil || m.dialog != "" || m.busy != "" {
		m.gesture = nil
		m.hover = nil
		return nil
	}
	pos := msg.Mouse()
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		m.gesture = nil
		m.hover = nil
		if msg.Button != tea.MouseLeft || pos.Y < 1 || pos.Y > m.height-3 {
			return nil
		}
		pane := m.mousePane(pos)
		cmd := m.focus(pane)
		if pane == editorPanel {
			top := 2 + tabRow
			if pos.Y >= top && pos.Y < m.editorHeight+top {
				m.gesture = &scrollGesture{pane: pane, x: pos.X, y: pos.Y}
				m.editor.BeginSelection(pos.X-m.rightOrigin()-1, pos.Y-top)
			}
			return cmd
		}
		m.gesture = &scrollGesture{pane: pane, x: pos.X, y: pos.Y}
		if (pane == sidebarPanel && pos.X == m.sideWidth && pos.Y >= 2 && pos.Y < m.height-3) ||
			(pane == resultsPanel && pos.Y == m.height-5) {
			m.gesture.track = true
			m.scrollToPointer(pane, pos)
		}
	case tea.MouseMotionMsg:
		if g := m.gesture; g != nil && (pos.X != g.x || pos.Y != g.y) {
			g.moved = true
			if g.pane == editorPanel {
				m.editor.ExtendSelection(pos.X-m.rightOrigin()-1, pos.Y-2-tabRow)
			} else if g.track {
				m.scrollToPointer(g.pane, pos)
			} else {
				m.scrollPane(g.pane, g.x-pos.X, g.y-pos.Y)
			}
			g.x, g.y = pos.X, pos.Y
		} else if m.gesture == nil {
			m.hover = &pos
		}
	case tea.MouseReleaseMsg:
		g := m.gesture
		m.gesture = nil
		m.hover = &pos
		if g != nil && g.pane == editorPanel {
			m.editor.EndSelection()
			if m.editor.HasSelection() {
				m.editing, m.visual = false, true
			}
		}
		if g != nil && g.pane == sidebarPanel && !g.track && !g.moved && pos.X == g.x && pos.Y == g.y {
			return m.tapSidebar(pos.Y)
		}
		if g != nil && g.pane == resultsPanel && !g.track && !g.moved && pos.X == g.x && pos.Y == g.y {
			return m.tapResultCell(pos)
		}
	case tea.MouseWheelMsg:
		if pos.Y < 1 || pos.Y > m.height-3 {
			return nil
		}
		pane := m.mousePane(pos)
		switch pos.Button {
		case tea.MouseWheelUp:
			m.scrollPane(pane, 0, -3)
		case tea.MouseWheelDown:
			m.scrollPane(pane, 0, 3)
		case tea.MouseWheelLeft:
			m.scrollPane(pane, -8, 0)
		case tea.MouseWheelRight:
			m.scrollPane(pane, 8, 0)
		}
	}
	return nil
}

func (m *Model) tapResultCell(pos tea.Mouse) tea.Cmd {
	if pos.Y == m.height-4 && len(m.resultLines) > 0 {
		x := pos.X - m.rightOrigin() - 1
		switch {
		case m.canEditResult() && x >= m.rightWidth-len(editResultButton) && x < m.rightWidth:
			return m.openRecordEditor()
		case x >= 0 && x < 3:
			m.changePage(-1)
		case x >= 4 && x < 7:
			m.changePage(1)
		case x >= 8 && x < 13:
			m.togglePageSize()
		}
		return nil
	}
	x, y := pos.X-m.rightOrigin()-1, pos.Y-m.resultsTop()-1
	if x < 0 || x >= m.rightWidth || y < 0 || y >= m.resultsHeight {
		return nil
	}
	row := m.results.YOffset() + y
	if row == 0 || row >= m.results.TotalLineCount() {
		return nil
	}
	for column, end := range m.resultColumns {
		if x+m.results.XOffset() < end {
			m.selectCell(row, column)
			break
		}
	}
	return nil
}

func (m *Model) mousePane(pos tea.Mouse) panel {
	if pos.X < m.rightOrigin() {
		return sidebarPanel
	}
	if m.expandedPane == editorPanel || pos.Y < m.resultsTop() {
		return editorPanel
	}
	return resultsPanel
}

func (m *Model) tapSidebar(y int) tea.Cmd {
	rows := m.treeRows()
	start, end := m.sidebarRange(len(rows))
	if index := start + y - 2; y >= 2 && index < end {
		m.selected = index
		node := rows[index]
		if node.kind == columnNode {
			return nil
		}
		if node.kind != objectNode {
			return m.toggleNode(node, !m.expanded(node))
		}
		if _, ok := m.session.(provider.ColumnLister); ok {
			return m.toggleNode(node, !m.expanded(node))
		}
		m.bindFirstMongoDatabase(node.database)
	}
	return nil
}

func (m *Model) scrollPane(pane panel, dx, dy int) {
	switch pane {
	case sidebarPanel:
		limit := max(0, len(m.treeRows())-(m.height-5))
		m.sideOffset = min(limit, max(0, m.sideOffset+dy))
	case resultsPanel:
		m.results.SetYOffset(m.results.YOffset() + dy)
		m.results.SetXOffset(m.results.XOffset() + dx)
	}
}

func (m *Model) scrollToPointer(pane panel, pos tea.Mouse) {
	if pane == sidebarPanel {
		rows, visible := len(m.treeRows()), m.height-5
		m.sideOffset = trackOffset(pos.Y-2, visible, rows)
	} else {
		m.results.SetXOffset(trackOffset(pos.X-m.rightOrigin()-1, m.rightWidth, m.resultWidth))
	}
}

func trackOffset(position, visible, total int) int {
	position = min(visible-1, max(0, position))
	return position * max(0, total-visible) / max(1, visible-1)
}
