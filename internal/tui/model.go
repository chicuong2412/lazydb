package tui

import (
	"context"
	"time"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/yourname/lazydb/internal/connection"
	"github.com/yourname/lazydb/internal/provider"
)

type panel int

const (
	sidebarPanel panel = iota
	editorPanel
	resultsPanel
)

type Model struct {
	RecordEditor           func() (string, error)
	PostgresLanguageServer func() (bool, error)
	manager                connection.Manager
	profiles               []connection.Profile
	session                provider.Session
	active                 connection.Profile
	database               string
	serverOpen             bool
	databasesHidden        bool
	databases              []string
	branches               map[string]*databaseBranch
	selected               int
	sideOffset             int
	gesture                *scrollGesture
	hover                  *tea.Mouse

	panel                                              panel
	explorerHidden                                     bool
	expandedPane                                       panel
	editing                                            bool
	visual                                             bool
	width, height                                      int
	sideWidth, rightWidth, editorHeight, resultsHeight int
	editor                                             textarea.Model
	results                                            viewport.Model
	resultWidth                                        int
	completion                                         *sqlCompletion
	catalog                                            map[string][]catalogColumn
	catalogRequests                                    map[string]*catalogRequest
	resultColumns                                      []int
	resultHeader                                       string
	resultLines                                        []string
	page, pageSize                                     int
	cellRow, cellColumn                                int
	recordSource                                       *recordSource
	recordEdit                                         *recordEditor
	form                                               *form
	dialog                                             string
	status                                             string
	busy                                               string
	cancel                                             context.CancelFunc
	quitting                                           bool
	rows, maxRows                                      int
}

func New(manager connection.Manager, profiles []connection.Profile, rows, maxRows int) *Model {
	m := &Model{
		manager: manager, profiles: profiles, rows: rows, maxRows: maxRows, pageSize: 50,
		editor: textarea.New(), results: viewport.New(),
		status: "Select a connection or press a to add one",
	}
	m.editor.Placeholder = "SQL or MongoDB Extended JSON"
	m.editor.CharLimit = 0
	m.editor.Prompt = " "
	m.editor.ShowLineNumbers = false
	m.editor.SetVirtualCursor(false)
	styles := m.editor.Styles()
	styles.Focused.Base = surface
	styles.Blurred.Base = surface
	styles.Focused.EndOfBuffer = surface
	styles.Blurred.EndOfBuffer = surface
	styles.Focused.CursorLine = surface.Background(lipgloss.Color("#504A46"))
	m.editor.SetStyles(styles)
	m.results.SetHorizontalStep(8)
	return m
}

func (m *Model) Init() tea.Cmd { return nil }
func (m *Model) Close()        { connection.Close(m.session) }

type finished struct {
	err        error
	status     string
	profiles   []connection.Profile
	changed    bool
	removed    string
	request    *connectRequest
	session    provider.Session
	databases  []string
	database   string
	objects    []provider.Object
	table      *treeNode
	columns    []provider.Column
	listed     bool
	result     string
	hasResult  bool
	columnsEnd []int
	documents  []string
	preview    bool
	records    *recordSource
	saved      bool
}

type connectRequest struct {
	profile connection.Profile
	secret  *string
	test    bool
}

func (m *Model) start(label string, timeout time.Duration, work func(context.Context) finished) tea.Cmd {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.cancel, m.busy = cancel, label
	return func() tea.Msg {
		defer cancel()
		return work(ctx)
	}
}

func (m *Model) connect(req connectRequest) tea.Cmd {
	manager, previous := m.manager, m.session
	label := "Connecting"
	if req.test {
		label = "Testing connection"
	}
	return m.start(label, connection.ConnectTimeout, func(ctx context.Context) finished {
		s, err := manager.Connect(ctx, req.profile, req.secret)
		req.secret = nil
		if err != nil {
			return finished{err: err, request: &req}
		}
		if req.test {
			connection.Close(s)
			return finished{status: "Connection test passed"}
		}
		connection.Close(previous)
		return finished{status: "Connected to " + req.profile.Name, request: &req, session: s}
	})
}
