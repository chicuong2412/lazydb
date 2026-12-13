package provider

import "context"

const (
	DefaultRows    = 100
	DefaultMaxRows = 1000
)

type Provider interface {
	Name() string
	Connect(context.Context, string) (Session, error)
}

type Session interface {
	Ping(context.Context) error
	ListDatabases(context.Context) ([]string, error)
	ListObjects(context.Context, string) ([]Object, error)
	Execute(context.Context, Query) (*Result, error)
	Close(context.Context) error
}

type Object struct {
	Name, Schema, Type string
}

type Column struct {
	Name, Type string
}

type ColumnLister interface {
	ListColumns(context.Context, string, Object) ([]Column, error)
}

type RecordPreviewer interface {
	Preview(context.Context, string, Object, int) (*Result, error)
}

type RecordEdit struct {
	Label, Text string
	Save        func(context.Context, string) error
}

type Query struct {
	Database string
	Text     string
	MaxRows  int
}

func (q Query) Limit() int {
	if q.MaxRows <= 0 {
		return DefaultRows
	}
	return q.MaxRows
}

type Result struct {
	Columns      []string
	Rows         [][]any
	Documents    []map[string]any
	RowsAffected int64
	Truncated    bool
	Message      string
	Edit         func(row int) (RecordEdit, error)
}
