package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
)

// W3C Trace Context, version 00 (ADR 0017).
var traceparentPattern = regexp.MustCompile(`^00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$`)

const (
	zeroTraceID = "00000000000000000000000000000000"
	zeroSpanID  = "0000000000000000"
)

// Trace identifies a request in logs and responses.
type Trace struct {
	TraceID string
	SpanID  string
}

type traceKey struct{}

// traceFrom reuses the trace-id of a valid traceparent and always opens a new span.
func traceFrom(traceparent string) Trace {
	t := Trace{SpanID: randomHex(8)}
	if m := traceparentPattern.FindStringSubmatch(traceparent); m != nil && m[1] != zeroTraceID && m[2] != zeroSpanID {
		t.TraceID = m[1]
	} else {
		t.TraceID = randomHex(16)
	}
	return t
}

func withTrace(ctx context.Context, t Trace) context.Context {
	return context.WithValue(ctx, traceKey{}, t)
}

// TraceFrom returns the trace of a request context.
func TraceFrom(ctx context.Context) Trace {
	t, _ := ctx.Value(traceKey{}).(Trace)
	return t
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // crypto/rand.Read never fails (Go 1.24+).
	return hex.EncodeToString(b)
}
