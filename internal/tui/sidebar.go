package tui

import (
	"context"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/yourname/lazydb/internal/connection"
	"github.com/yourname/lazydb/internal/provider"
)

type nodeKind int

const (
	connectionNode nodeKind = iota
	databasesNode
	databaseNode
	objectsNode
	schemaNode
	objectNode
	columnNode
)

type treeNode struct {
	kind             nodeKind
	profile          int
	database, schema string
	object           provider.Object
	column           provider.Column
}

type databaseBranch struct {
	open, loaded  bool
	objectsHidden bool
	objects       []provider.Object
	schemas       []string
	bySchema      map[string][]provider.Object
	schemaOpen    map[string]bool
	tables        map[provider.Object]*tableBranch
}

type tableBranch struct {
	open, loaded bool
	columns      []provider.Column
}

func (m *Model) treeRows() []treeNode {
	var rows []treeNode
	for i, p := range m.profiles {
		rows = append(rows, treeNode{kind: connectionNode, profile: i})
		if !m.serverOpen || m.active.ID != p.ID {
			continue
		}
		rows = append(rows, treeNode{kind: databasesNode, profile: i})
		if m.databasesHidden {
			continue
		}
		for _, database := range m.databases {
			node := treeNode{kind: databaseNode, profile: i, database: database}
			rows = append(rows, node)
			branch := m.branches[database]
			if branch == nil || !branch.open {
				continue
			}
			group := node
			group.kind = objectsNode
			rows = append(rows, group)
			if branch.objectsHidden {
				continue
			}
			if len(branch.schemas) == 0 {
				rows = branch.appendObjects(rows, group, branch.objects)
			}
			for _, schema := range branch.schemas {
				group := treeNode{kind: schemaNode, profile: i, database: database, schema: schema}
				rows = append(rows, group)
				if branch.schemaOpen[schema] {
					rows = branch.appendObjects(rows, group, branch.bySchema[schema])
				}
			}
		}
	}
	return rows
}

func (b *databaseBranch) appendObjects(rows []treeNode, parent treeNode, objects []provider.Object) []treeNode {
	for _, object := range objects {
		row := parent
		row.kind, row.object = objectNode, object
		rows = append(rows, row)
		if table := b.tables[object]; table != nil && table.open {
			row.kind = columnNode
			for _, column := range table.columns {
				row.column = column
				rows = append(rows, row)
			}
		}
	}
	return rows
}

func (n treeNode) parent() treeNode {
	switch n.kind {
	case columnNode:
		n.column, n.kind = provider.Column{}, objectNode
	case objectNode:
		n.object, n.kind = provider.Object{}, schemaNode
		if n.schema == "" {
			n.kind = objectsNode
		}
	case schemaNode:
		n.schema, n.kind = "", objectsNode
	case objectsNode:
		n.kind = databaseNode
	case databaseNode:
		n.database, n.kind = "", databasesNode
	case databasesNode:
		n.kind = connectionNode
	}
	return n
}

func (m *Model) selectedNode(rows []treeNode) (treeNode, bool) {
	if m.selected >= len(rows) {
		return treeNode{}, false
	}
	return rows[m.selected], true
}

func (m *Model) restoreSelection(node treeNode) {
	rows := m.treeRows()
	for {
		if index := slices.Index(rows, node); index >= 0 {
			m.selected = index
			m.revealSelection(len(rows))
			return
		}
		if node.kind == connectionNode {
			m.selected = max(0, min(m.selected, len(rows)-1))
			m.revealSelection(len(rows))
			return
		}
		node = node.parent()
	}
}

func (m *Model) expanded(node treeNode) bool {
	switch node.kind {
	case connectionNode:
		return m.serverOpen && m.profiles[node.profile].ID == m.active.ID
	case databasesNode:
		return !m.databasesHidden
	case databaseNode:
		branch := m.branches[node.database]
		return branch != nil && branch.open
	case objectsNode:
		return !m.branches[node.database].objectsHidden
	case schemaNode:
		return m.branches[node.database].schemaOpen[node.schema]
	case objectNode:
		table := m.branches[node.database].tables[node.object]
		return table != nil && table.open
	}
	return false
}

func (m *Model) toggleNode(node treeNode, open bool) tea.Cmd {
	switch node.kind {
	case connectionNode:
		p := m.profiles[node.profile]
		if p.ID != m.active.ID || m.session == nil {
			return m.connect(connectRequest{profile: p})
		}
		m.serverOpen = open
		if open && m.databases == nil {
			return m.loadDatabases()
		}
	case databasesNode:
		m.databasesHidden = !open
	case databaseNode:
		branch := m.branches[node.database]
		if branch == nil {
			branch = &databaseBranch{schemaOpen: make(map[string]bool), tables: make(map[provider.Object]*tableBranch)}
			m.branches[node.database] = branch
		}
		branch.open = open
		if open {
			m.bindFirstMongoDatabase(node.database)
			if !branch.loaded {
				return m.loadObjects(node.database)
			}
		}
	case objectsNode:
		m.branches[node.database].objectsHidden = !open
	case schemaNode:
		m.branches[node.database].schemaOpen[node.schema] = open
		if open {
			m.bindFirstMongoDatabase(node.database)
		}
	case objectNode:
		m.bindFirstMongoDatabase(node.database)
		lister, ok := m.session.(provider.ColumnLister)
		if !ok {
			return m.selectObject(node.database, node.object)
		}
		branch := m.branches[node.database]
		table := branch.tables[node.object]
		if table == nil {
			table = &tableBranch{}
			branch.tables[node.object] = table
		}
		table.open = open
		if open && !table.loaded {
			return m.loadColumns(lister, node)
		}
	}
	return nil
}

func (m *Model) loadColumns(lister provider.ColumnLister, node treeNode) tea.Cmd {
	return m.start("Loading columns", connection.ConnectTimeout, func(ctx context.Context) finished {
		columns, err := lister.ListColumns(ctx, node.database, node.object)
		status := "F6: preview rows in " + node.object.Name
		if len(columns) == 0 {
			status = "No visible columns in " + node.object.Name
		}
		return finished{table: &node, columns: columns, status: status, err: err}
	})
}

func (m *Model) bindFirstMongoDatabase(database string) {
	if m.bufferConnected() && m.active.Provider == "mongodb" && m.database == "" {
		m.database = database
		m.status = "Using database " + database
	}
}

func (m *Model) loadDatabases() tea.Cmd {
	s := m.session
	return m.start("Loading databases", connection.ConnectTimeout, func(ctx context.Context) finished {
		databases, err := s.ListDatabases(ctx)
		status := "Select a database to expand"
		if len(databases) == 0 {
			status = "No accessible databases"
		}
		return finished{databases: append([]string{}, databases...), listed: true, status: status, err: err}
	})
}

func (m *Model) loadObjects(database string) tea.Cmd {
	delete(m.catalog, database)
	delete(m.catalogRequests, database)
	s := m.session
	return m.start("Loading tables / collections", connection.ConnectTimeout, func(ctx context.Context) finished {
		objects, err := s.ListObjects(ctx, database)
		status := "Loaded objects in " + database
		if len(objects) == 0 {
			status = "No visible tables or collections in " + database
		}
		return finished{database: database, objects: objects, status: status, err: err}
	})
}

func (b *databaseBranch) setObjects(objects []provider.Object, postgres bool) {
	b.loaded, b.objects = true, objects
	if !postgres {
		return
	}
	b.schemas, b.bySchema = nil, make(map[string][]provider.Object)
	for _, object := range objects {
		if _, exists := b.bySchema[object.Schema]; !exists {
			b.schemas = append(b.schemas, object.Schema)
		}
		b.bySchema[object.Schema] = append(b.bySchema[object.Schema], object)
	}
}

func (m *Model) sidebarRange(count int) (start, end int) {
	limit := max(1, m.height-5)
	start = min(max(0, m.sideOffset), max(0, count-limit))
	return start, min(start+limit, count)
}

func (m *Model) revealSelection(count int) {
	start, end := m.sidebarRange(count)
	if m.selected < start {
		m.sideOffset = m.selected
	} else if m.selected >= end && end > start {
		m.sideOffset = start + m.selected - end + 1
	}
}
