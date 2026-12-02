package usecase

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"testing"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
)

// BenchmarkIngestEvents measures the CPU cost of validating, pseudonymizing
// and redacting a batch, without the database (ADR 0016).
func BenchmarkIngestEvents(b *testing.B) {
	for _, size := range []int{1, 50, 500} {
		events := make([]any, size)
		for i := range events {
			events[i] = event(func(e map[string]any) {
				e["event_id"] = fmt.Sprintf("0193a5b0-7c1e-7d2a-9f3b-%012d", i)
			})
		}
		body, err := json.Marshal(events)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprintf("batch of %d", size), func(b *testing.B) {
			u := newUseCase(entity.IdentityHMAC, &fakeStore{})
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := u.Execute(context.Background(), request(body)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
