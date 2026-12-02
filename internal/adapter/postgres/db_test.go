package postgres

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

func TestDeadlineConn(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			defer c.Close()
			time.Sleep(2 * time.Second) // a frozen server: accepts, never answers
		}
	}()
	d := deadlineDialer{timeout: 100 * time.Millisecond}

	t.Run("given a server that never answers when reading then the read fails at the deadline", func(t *testing.T) {
		c, err := d.DialTimeout("tcp", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if _, err := c.Write([]byte("ping")); err != nil {
			t.Fatalf("Write() = %v", err)
		}
		start := time.Now()
		_, err = c.Read(make([]byte, 1))
		if !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start) > time.Second {
			t.Errorf("Read() = %v after %v", err, time.Since(start))
		}
		if !isConnectionError(err) {
			t.Error("a read timeout is not a connection error for the breaker")
		}
	})
	t.Run("given a closed connection when reading or writing then setting the deadline fails", func(t *testing.T) {
		c, err := d.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		if _, err := c.Read(make([]byte, 1)); err == nil {
			t.Error("Read() succeeded")
		}
		if _, err := c.Write([]byte("x")); err == nil {
			t.Error("Write() succeeded")
		}
	})
	t.Run("given nothing listening when dialing then it fails", func(t *testing.T) {
		if _, err := d.DialTimeout("tcp", "127.0.0.1:1", time.Second); err == nil {
			t.Error("Dial() succeeded")
		}
	})
	t.Run("given an invalid DSN when opening then it fails without echoing it", func(t *testing.T) {
		if _, err := Open("postgres://u:secret@host:notaport/db", 1); err == nil || containsSecret(err.Error()) {
			t.Errorf("Open() = %v", err)
		}
	})
}
