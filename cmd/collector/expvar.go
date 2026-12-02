package main

import (
	"expvar"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/postgres"
)

func publishBreaker(b *postgres.Breaker) {
	expvar.Publish("collector_breaker_state", expvar.Func(func() any { return string(b.State()) }))
}
