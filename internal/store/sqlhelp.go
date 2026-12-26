package store

import (
	"context"
	"database/sql"
)

type sqlQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

type sqlCtxQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func scanRows[T any](rows *sql.Rows, scan func(*sql.Rows) (T, error)) ([]T, error) {
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func queryAll[T any](q sqlQuerier, query string, scan func(*sql.Rows) (T, error), args ...any) ([]T, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	return scanRows(rows, scan)
}

func queryAllCtx[T any](ctx context.Context, q sqlCtxQuerier, query string, scan func(*sql.Rows) (T, error), args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanRows(rows, scan)
}

func queryStrings(q sqlQuerier, query string, args ...any) ([]string, error) {
	return queryAll(q, query, func(rows *sql.Rows) (string, error) {
		var s string
		err := rows.Scan(&s)
		return s, err
	}, args...)
}

type queryRower interface {
	QueryRow(string, ...any) *sql.Row
}

type dbCtx struct {
	ctx context.Context
	db  *sql.DB
}

func (d dbCtx) QueryRow(q string, args ...any) *sql.Row {
	return d.db.QueryRowContext(d.ctx, q, args...)
}
