package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/yourname/lazydb/internal/provider"
)

type Provider struct{}

func New() Provider { return Provider{} }

func (Provider) Name() string { return "postgres" }

func (Provider) Connect(ctx context.Context, uri string) (provider.Session, error) {
	config, err := pgxpool.ParseConfig(uri)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection settings")
	}
	config.MaxConns = 1
	config.MinConns = 0
	config.MinIdleConns = 0
	if config.ConnConfig.Database == "" {
		config.ConnConfig.Database = "postgres"
	}
	if config.ConnConfig.ConnectTimeout <= 0 || config.ConnConfig.ConnectTimeout > 5*time.Second {
		config.ConnConfig.ConnectTimeout = 5 * time.Second
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errors.New("could not initialize PostgreSQL connection")
	}
	return &session{pool}, nil
}

type session struct {
	pool *pgxpool.Pool
}

func (s *session) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *session) Close(context.Context) error {
	s.pool.Close()
	return nil
}

func (s *session) ListDatabases(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT datname FROM pg_database
		WHERE datallowconn AND NOT datistemplate AND has_database_privilege(datname, 'CONNECT') ORDER BY datname`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *session) databasePool(ctx context.Context, database string) (*pgxpool.Pool, func(), error) {
	config := s.pool.Config()
	if database == "" || database == config.ConnConfig.Database {
		return s.pool, func() {}, nil
	}
	// ponytail: reuse the main pool; use a short-lived pool for other databases until reuse matters.
	config.ConnConfig.Database = database
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, nil, errors.New("could not open selected PostgreSQL database")
	}
	return pool, pool.Close, nil
}

func (s *session) ListObjects(ctx context.Context, database string) ([]provider.Object, error) {
	pool, closePool, err := s.databasePool(ctx, database)
	if err != nil {
		return nil, err
	}
	defer closePool()
	rows, err := pool.Query(ctx, `SELECT table_name, table_schema, table_type FROM information_schema.tables
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema') ORDER BY table_schema, table_name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[provider.Object])
}

func (s *session) ListColumns(ctx context.Context, database string, object provider.Object) ([]provider.Column, error) {
	pool, closePool, err := s.databasePool(ctx, database)
	if err != nil {
		return nil, err
	}
	defer closePool()
	rows, err := pool.Query(ctx, `SELECT column_name, CASE WHEN data_type IN ('ARRAY', 'USER-DEFINED')
		THEN udt_name ELSE data_type END FROM information_schema.columns
		WHERE table_schema = $1 AND table_name = $2 ORDER BY ordinal_position`, object.Schema, object.Name)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[provider.Column])
}

func (s *session) Execute(ctx context.Context, q provider.Query) (*provider.Result, error) {
	return s.execute(ctx, q, nil)
}

func (s *session) execute(ctx context.Context, q provider.Query, preview *provider.Object) (*provider.Result, error) {
	pool, closePool, err := s.databasePool(ctx, q.Database)
	if err != nil {
		return nil, err
	}
	defer closePool()
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()

	queryCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if preview == nil {
		if table, from := editableTable(q.Text); table != "" {
			var object provider.Object
			err := tx.QueryRow(queryCtx, `SELECT n.nspname, c.relname
				FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
				WHERE c.oid = pg_catalog.to_regclass($1) AND c.relkind IN ('r', 'p')
				AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_temp_%'`, pgx.QueryExecModeExec, table).Scan(&object.Schema, &object.Name)
			if err == nil {
				// Qualify system columns so references in subqueries cannot change their source.
				name := pgx.Identifier{object.Name}.Sanitize()
				q.Text = "SELECT *, " + name + ".tableoid, " + name + ".ctid, " + name + ".xmin " + q.Text[from:]
				preview = &object
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
	}
	// Extended protocol accepts one statement, even if the URI selects simple protocol.
	rows, err := tx.Query(queryCtx, q.Text, pgx.QueryExecModeExec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &provider.Result{}
	fields := rows.FieldDescriptions()
	var snapshots [][]*string
	if preview != nil && len(fields) >= 3 && fields[len(fields)-3].Name == "tableoid" && fields[len(fields)-2].Name == "ctid" && fields[len(fields)-1].Name == "xmin" {
		fields = fields[:len(fields)-3]
		result.Edit = func(row int) (provider.RecordEdit, error) {
			return s.rowEdit(q.Database, *preview, result.Columns, snapshots[row]), nil
		}
	}
	for _, field := range fields {
		result.Columns = append(result.Columns, field.Name)
	}
	for rows.Next() {
		if len(result.Rows) == q.Limit() {
			result.Truncated = true
			// Stop the wire stream rather than draining an unbounded result.
			cancel()
			return result, nil
		}
		values, err := rows.Values()
		if err != nil {
			cancel()
			return nil, err
		}
		if result.Edit != nil {
			raw := rows.RawValues()
			texts := make([]*string, len(raw))
			for i, value := range raw {
				if value != nil {
					text := string(value)
					texts[i] = &text
				}
			}
			snapshots = append(snapshots, texts)
		}
		result.Rows = append(result.Rows, values[:len(fields)])
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result.RowsAffected = rows.CommandTag().RowsAffected()
	if len(result.Columns) == 0 {
		result.Message = rows.CommandTag().String()
	}
	return result, nil
}
