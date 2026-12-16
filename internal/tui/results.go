package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const editResultButton = "[Edit]"

func (m *Model) canEditResult() bool {
	return m.bufferConnected() && m.recordSource != nil && len(m.resultLines) > 0
}

func (m *Model) pageCount() int {
	return max(1, (len(m.resultLines)+m.pageSize-1)/m.pageSize)
}

func (m *workspaceBuffer) showPage() {
	start := m.page * m.pageSize
	lines := m.resultLines[start:min(start+m.pageSize, len(m.resultLines))]
	if len(m.resultColumns) > 0 {
		m.setResultContent(m.resultHeader + "\n" + strings.Join(lines, "\n"))
	} else {
		m.setResultContent(strings.Join(lines, "\n\n"))
	}
}

func (m *Model) changePage(delta int) {
	page := min(max(0, m.page+delta), m.pageCount()-1)
	if page != m.page {
		m.page = page
		m.showPage()
	}
}

func (m *Model) togglePageSize() {
	if len(m.resultLines) == 0 {
		return
	}
	first := m.page * m.pageSize
	m.pageSize = 150 - m.pageSize
	m.page = first / m.pageSize
	m.showPage()
}

func (m *Model) pagerView() string {
	if len(m.resultLines) == 0 {
		return ""
	}
	previous, next := accent, accent
	if m.page == 0 {
		previous = muted
	}
	if m.page+1 == m.pageCount() {
		next = muted
	}
	pager := previous.Render("[‹]") + " " + next.Render("[›]") + " " + accent.Render(fmt.Sprintf("[%3d]", m.pageSize)) + fmt.Sprintf(" %d/%d", m.page+1, m.pageCount())
	if m.canEditResult() {
		buttonStart := m.rightWidth - len(editResultButton)
		pager = ansi.Truncate(pager, buttonStart-1, "…")
		pager += strings.Repeat(" ", buttonStart-ansi.StringWidth(pager)) + accent.Render(editResultButton)
	}
	return pager
}

func (m *Model) cellBounds() (start, end int) {
	if m.cellColumn > 0 {
		start = m.resultColumns[m.cellColumn-1] + 3
	}
	return start, m.resultColumns[m.cellColumn]
}

func (m *Model) moveCell(key string) bool {
	row, column := m.cellRow, m.cellColumn
	switch key {
	case "up", "k":
		row--
	case "down", "j":
		row++
	case "left", "h":
		column--
	case "right", "l":
		column++
	default:
		return false
	}
	m.selectCell(row, column)
	return true
}

func (m *Model) selectCell(row, column int) {
	if len(m.resultColumns) == 0 || m.results.TotalLineCount() <= 1 {
		return
	}
	m.cellRow = min(max(1, row), m.results.TotalLineCount()-1)
	m.cellColumn = min(max(0, column), len(m.resultColumns)-1)
	m.revealCell()
}

func (m *Model) revealCell() {
	if len(m.resultColumns) == 0 || m.results.TotalLineCount() <= 1 {
		return
	}
	y := m.results.YOffset()
	switch {
	case m.cellRow < y:
		m.results.SetYOffset(m.cellRow)
	case m.cellRow >= y+m.resultsHeight:
		m.results.SetYOffset(m.cellRow - m.resultsHeight + 1)
	}
	start, end := m.cellBounds()
	x := m.results.XOffset()
	switch {
	case start < x || end-start > m.rightWidth:
		m.results.SetXOffset(start)
	case end > x+m.rightWidth:
		m.results.SetXOffset(end - m.rightWidth)
	}
}
