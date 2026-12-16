package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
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
	PostgresLanguageServer func() (bool, error)
	*workspaceBuffer
	buffers         []*workspaceBuffer
	nextQuery       int
	runningBuffer   *workspaceBuffer
	pendingClose    *workspaceBuffer
	manager         connection.Manager
	profiles        []connection.Profile
	session         provider.Session
	active          connection.Profile
	serverOpen      bool
	databasesHidden bool
	databases       []string
	branches        map[string]*databaseBranch
	selected        int
	sideOffset      int
	gesture         *scrollGesture
	hover           *tea.Mouse

	explorerHidden                                     bool
	width, height                                      int
	sideWidth, rightWidth, editorHeight, resultsHeight int
	completion                                         *sqlCompletion
	catalog                                            map[string][]catalogColumn
	catalogRequests                                    map[string]*catalogRequest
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
		manager: manager, profiles: profiles, rows: rows, maxRows: maxRows,
	}
	m.workspaceBuffer = m.addQueryBuffer("", sidebarPanel)
	m.status = "Select a connection or press a to add one"
	return m
}

func (m *Model) Init() tea.Cmd { return nil }
func (m *Model) Close()        { connection.Close(m.session) }

type finished struct {
	buffer     *workspaceBuffer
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
