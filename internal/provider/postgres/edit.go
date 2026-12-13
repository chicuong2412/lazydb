package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yourname/lazydb/internal/provider"
)

const tableIdentifier = `(?:"(?:[^"]|"")+"|[a-z_][a-z0-9_$]*)`

var editableSelect = regexp.MustCompile(`(?i)^\s*select\s+\*\s+(from\s+(?P<table>` + tableIdentifier + `(?:\s*\.\s*` + tableIdentifier + `)?))(?:\s+(?:where|order\s+by|limit|offset|fetch)\b|\s*;?\s*$)`)
var ambiguousSelect = regexp.MustCompile(`(?i)\b(?:union|intersect|except|into)\b`)

// ponytail: recognize plain SELECT *; use a PostgreSQL parser before supporting joins or projections.
func editableTable(query string) (table string, from int) {
	match := editableSelect.FindStringSubmatchIndex(query)
	if match == nil || ambiguousSelect.MatchString(query) {
		return "", 0
	}
	return query[match[4]:match[5]], match[2]
}

func (s *session) Preview(ctx context.Context, database string, object provider.Object, limit int) (*provider.Result, error) {
	table := pgx.Identifier{object.Schema, object.Name}.Sanitize()
	q := provider.Query{Database: database, MaxRows: limit}
	if object.Type != "BASE TABLE" || object.Schema == "pg_catalog" || object.Schema == "information_schema" {
		q.Text = fmt.Sprintf("SELECT * FROM %s LIMIT %d", table, q.Limit())
		return s.Execute(ctx, q)
	}
	q.Text = fmt.Sprintf("SELECT t.*, t.tableoid, t.ctid, t.xmin FROM %s AS t LIMIT %d", table, q.Limit())
	return s.execute(ctx, q, &object)
}

func (s *session) rowEdit(database string, object provider.Object, columns []string, row []*string) provider.RecordEdit {
	original := make(map[string]*string, len(columns))
	for i, column := range columns {
		original[column] = row[i]
	}
	text, _ := json.MarshalIndent(original, "", "  ")
	table := pgx.Identifier{object.Schema, object.Name}.Sanitize()
	return provider.RecordEdit{Label: table, Text: string(text), Save: func(ctx context.Context, draft string) error {
		next, err := parseRow(draft, original)
		if err != nil {
			return err
		}
		args := []any{row[len(row)-3], row[len(row)-2], row[len(row)-1]}
		var assignments []string
		for _, column := range columns {
			before, after := original[column], next[column]
			if before == nil && after == nil || before != nil && after != nil && *before == *after {
				continue
			}
			args = append(args, after)
			assignments = append(assignments, fmt.Sprintf("%s = $%d", pgx.Identifier{column}.Sanitize(), len(args)))
		}
		if len(assignments) == 0 {
			return nil
		}
		pool, closePool, err := s.databasePool(ctx, database)
		if err != nil {
			return err
		}
		defer closePool()
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
		if err != nil {
			return err
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_ = tx.Rollback(cleanup)
		}()
		// Physical row version also works without a primary key. tableoid disambiguates partitions.
		query := fmt.Sprintf("UPDATE %s SET %s WHERE tableoid = $1 AND ctid = $2 AND xmin = $3", table, strings.Join(assignments, ", "))
		tag, err := tx.Exec(ctx, query, append([]any{pgx.QueryExecModeExec}, args...)...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("expected one updated row; refresh preview and check row or permissions")
		}
		return tx.Commit(ctx)
	}}
}

func parseRow(draft string, original map[string]*string) (map[string]*string, error) {
	dec := json.NewDecoder(strings.NewReader(draft))
	if token, err := dec.Token(); !json.Valid([]byte(draft)) || err != nil || token != json.Delim('{') {
		return nil, errors.New("enter one JSON object containing all row columns")
	}
	next := make(map[string]*string, len(original))
	for dec.More() {
		token, _ := dec.Token() // json.Valid and the opening delimiter guarantee an object key.
		column := token.(string)
		if _, known := original[column]; !known {
			return nil, fmt.Errorf("unknown column %q", column)
		}
		if _, seen := next[column]; seen {
			return nil, fmt.Errorf("duplicate column %q", column)
		}
		var value *string
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf(`column %q must be a JSON string (e.g. "42") or null`, column)
		}
		next[column] = value
	}
	if len(next) != len(original) {
		return nil, errors.New("keep all row columns; use null for SQL NULL")
	}
	return next, nil
}
