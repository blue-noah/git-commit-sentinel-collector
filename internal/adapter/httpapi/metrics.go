package httpapi

import (
	"expvar"
	"strconv"
	"time"
)

// latencyBuckets are the upper bounds, in milliseconds, of the histogram (ADR 0010).
var latencyBuckets = []int64{10, 25, 50, 100, 250, 500, 1000, 2500, 5000}

// Metrics are published in /debug/vars by the caller (expvar.Publish), once.
type Metrics struct {
	EventsAccepted   expvar.Int
	EventsDuplicate  expvar.Int
	EventsRejected   expvar.Int
	EventsMismatched expvar.Int
	InFlight         expvar.Int
	Responses        expvar.Map // by status code
	LatencyMS        expvar.Map // le_10 … le_5000, inf
	// DashboardStreams counts open SSE streams, kept out of InFlight and LatencyMS (ADR 0021).
	DashboardStreams expvar.Int
}

// NewMetrics returns zeroed metrics with every latency bucket present.
func NewMetrics() *Metrics {
	m := &Metrics{}
	m.Responses.Init()
	m.LatencyMS.Init()
	for _, b := range latencyBuckets {
		m.LatencyMS.Add("le_"+strconv.FormatInt(b, 10), 0)
	}
	m.LatencyMS.Add("inf", 0)
	return m
}

// Publish registers the metrics under prefix in the global expvar registry.
func (m *Metrics) Publish(prefix string) {
	expvar.Publish(prefix+"events_accepted", &m.EventsAccepted)
	expvar.Publish(prefix+"events_duplicate", &m.EventsDuplicate)
	expvar.Publish(prefix+"events_rejected", &m.EventsRejected)
	expvar.Publish(prefix+"events_mismatched", &m.EventsMismatched)
	expvar.Publish(prefix+"requests_in_flight", &m.InFlight)
	expvar.Publish(prefix+"responses", &m.Responses)
	expvar.Publish(prefix+"latency_ms", &m.LatencyMS)
	expvar.Publish(prefix+"dashboard_streams", &m.DashboardStreams)
}

func (m *Metrics) observe(status int, d time.Duration) {
	m.Responses.Add(strconv.Itoa(status), 1)
	ms := d.Milliseconds()
	for _, b := range latencyBuckets {
		if ms <= b {
			m.LatencyMS.Add("le_"+strconv.FormatInt(b, 10), 1)
			return
		}
	}
	m.LatencyMS.Add("inf", 1)
}
