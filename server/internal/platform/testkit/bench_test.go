package testkit

import (
	"slices"
	"testing"
)

// iterationTB runs the cleanups at the end of each iteration, so that they are
// part of the cost.
type iterationTB struct {
	testing.TB
	cleanups []func()
}

func (t *iterationTB) Cleanup(f func()) { t.cleanups = append(t.cleanups, f) }

func (t *iterationTB) finish() {
	for _, cleanup := range slices.Backward(t.cleanups) {
		cleanup()
	}
}

// The cost of one more test, after the containers are up:
//
//	go test ./internal/platform/testkit -run '^$' -bench . -benchtime 50x
func BenchmarkPerTest(b *testing.B) {
	for _, helper := range []struct {
		name  string
		start func(testing.TB)
	}{
		{"Postgres", func(t testing.TB) { Postgres(t) }},
		{"RedisCache", func(t testing.TB) { RedisCache(t) }},
		{"RedisState", func(t testing.TB) { RedisState(t) }},
	} {
		b.Run(helper.name, func(b *testing.B) {
			// Starts the container before the measurement.
			helper.start(b)
			for b.Loop() {
				t := &iterationTB{TB: b}
				helper.start(t)
				t.finish()
			}
		})
	}
}
