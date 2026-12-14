// Package postgres implements the storage ports on PostgreSQL 15+ (ADR 0010).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/lib/pq"
)

// Pool settings fixed by ADR 0010.
const (
	connMaxLifetime = 30 * time.Minute
	connMaxIdleTime = 5 * time.Minute
	// TxTimeout bounds every write transaction (ADR 0010).
	TxTimeout = 5 * time.Second
	// ioTimeout bounds every socket read and write. lib/pq answers a cancelled
	// context only with a cancel request, which a frozen server never serves:
	// the deadline makes the blocked call fail instead of hanging. The roles'
	// statement_timeout (5 s) keeps healthy calls below it.
	ioTimeout = TxTimeout + time.Second
)

// Open returns a pool of at most maxConns connections. It does not connect:
// the first query does, and its failure is reported to the circuit breaker.
func Open(dsn string, maxConns int) (*sql.DB, error) {
	return open(dsn, maxConns, ioTimeout)
}

// OpenReports is Open for the reports role, whose reads last up to
// ReportTimeout (ADR 0021).
func OpenReports(dsn string, maxConns int) (*sql.DB, error) {
	return open(dsn, maxConns, ReportTimeout+time.Second)
}

func open(dsn string, maxConns int, timeout time.Duration) (*sql.DB, error) {
	dsn, err := withSchema(dsn)
	if err != nil {
		return nil, errors.New("opening database: invalid DSN")
	}
	connector, err := pq.NewConnector(dsn)
	if err != nil {
		return nil, errors.New("opening database: invalid DSN")
	}
	connector.Dialer(deadlineDialer{timeout: timeout})
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	db.SetConnMaxLifetime(connMaxLifetime)
	db.SetConnMaxIdleTime(connMaxIdleTime)
	return db, nil
}

// deadlineDialer implements pq.Dialer and pq.DialerContext.
type deadlineDialer struct {
	timeout time.Duration
	dialer  net.Dialer
}

func (d deadlineDialer) Dial(network, address string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, address)
}

func (d deadlineDialer) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return d.DialContext(ctx, network, address)
}

func (d deadlineDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	c, err := d.dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, fmt.Errorf("dialing the database: %w", err)
	}
	return &deadlineConn{Conn: c, timeout: d.timeout}, nil
}

// deadlineConn sets a fresh deadline before every read and write.
type deadlineConn struct {
	net.Conn
	timeout time.Duration
}

func (c *deadlineConn) Read(b []byte) (int, error) {
	if err := c.Conn.SetReadDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	return c.Conn.Read(b)
}

func (c *deadlineConn) Write(b []byte) (int, error) {
	if err := c.Conn.SetWriteDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	return c.Conn.Write(b)
}
