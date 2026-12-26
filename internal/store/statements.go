// Statements that stay compiled: SQLite takes as long to compile one of ours as
// to run it, and database/sql compiles the text again at every call.

package store

import (
	"context"
	"database/sql/driver"
	"regexp"

	"modernc.org/sqlite"
)

// keptStatements is how many compiled statements a connection keeps. The store
// has about 200 texts, and some that vary with the number of their arguments.
const keptStatements = 256

// connector opens connections that keep their statements compiled.
type connector struct{ driver.Connector }

func newConnector(dsn string) (connector, error) {
	c, err := sqlite.NewConnector(dsn)
	return connector{c}, err
}

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &keepConn{conn.(sqliteConn), map[string]*statement{}}, nil
}

// sqliteConn is what database/sql asks of a connection of the driver.
type sqliteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

// keepConn is used by one goroutine at a time, as every driver.Conn.
type keepConn struct {
	sqliteConn
	kept map[string]*statement
}

var plainVerb = regexp.MustCompile(`^\s*(SELECT|INSERT|UPDATE|DELETE|WITH)\b`)

type statement struct {
	driver.Stmt
	open bool // its rows are being read
}

// statement returns the compiled statement of the text, or nil if the call is
// to go to the driver as it is: another call reads rows of the same one, or the
// text is no plain read or write. A PRAGMA may act while it is compiled.
func (c *keepConn) statement(ctx context.Context, text string) (*statement, error) {
	if s := c.kept[text]; s != nil {
		if s.open {
			return nil, nil
		}
		return s, nil
	}
	if !plainVerb.MatchString(text) {
		return nil, nil
	}
	st, err := c.PrepareContext(ctx, text)
	if err != nil {
		return nil, err
	}
	if len(c.kept) >= keptStatements {
		for old, s := range c.kept {
			if !s.open {
				delete(c.kept, old)
				_ = s.Close()
				break
			}
		}
	}
	s := &statement{Stmt: st}
	c.kept[text] = s
	return s, nil
}

func (c *keepConn) QueryContext(ctx context.Context, text string, args []driver.NamedValue) (driver.Rows, error) {
	s, err := c.statement(ctx, text)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return c.sqliteConn.QueryContext(ctx, text, args)
	}
	rows, err := s.Stmt.(driver.StmtQueryContext).QueryContext(ctx, args)
	if err != nil {
		return nil, err
	}
	s.open = true
	return &keptRows{rows.(sqliteRows), s}, nil
}

func (c *keepConn) ExecContext(ctx context.Context, text string, args []driver.NamedValue) (driver.Result, error) {
	if len(args) == 0 { // a script, or a step of a migration
		return c.sqliteConn.ExecContext(ctx, text, args)
	}
	s, err := c.statement(ctx, text)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return c.sqliteConn.ExecContext(ctx, text, args)
	}
	return s.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
}

func (c *keepConn) Close() error {
	for _, s := range c.kept {
		_ = s.Close()
	}
	return c.sqliteConn.Close()
}

type sqliteRows interface {
	driver.Rows
	driver.RowsColumnScanner
}

type keptRows struct {
	sqliteRows
	of *statement
}

func (r *keptRows) Close() error {
	err := r.sqliteRows.Close() // which makes the statement ready for the next call
	r.of.open = false
	return err
}
