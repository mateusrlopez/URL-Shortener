package identity

import (
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"
)

// BenchmarkResponseTime measures the response time of sign-up, resend and
// recovery for each state of an account (AC-AUT-03). It asserts nothing about time: it
// reports the median and the 95th percentile of each case. The cases take
// turns, so that a change in the load of the machine reaches all of them, and
// each request waits for the email of the one before it.
//
//	go test ./internal/identity -run '^$' -bench ResponseTime -benchtime 300x
func BenchmarkResponseTime(b *testing.B) {
	in := newInstance(b, nil)
	const unverified, verified = "unverified@example.com", "verified@example.com"
	in.signUp(b, unverified, password)
	in.smtp.next(b)
	in.signUp(b, verified, password)
	wantStatus(b, in.verify(b, in.smtp.nextToken(b, verified)), http.StatusNoContent)

	round := 0
	cases := []struct {
		name  string
		call  func() response
		sends bool
	}{
		{"signup-new", func() response { return in.signUp(b, "new"+strconv.Itoa(round)+"@example.com", password) }, true},
		{"signup-unverified", func() response { return in.signUp(b, unverified, password) }, true},
		{"signup-verified", func() response { return in.signUp(b, verified, password) }, true},
		{"resend-unknown", func() response { return in.resend(b, "unknown@example.com") }, false},
		{"resend-unverified", func() response { return in.resend(b, unverified) }, true},
		{"resend-verified", func() response { return in.resend(b, verified) }, false},
		{"recovery-unknown", func() response { return in.requestRecovery(b, "unknown@example.com") }, false},
		{"recovery-unverified", func() response { return in.requestRecovery(b, unverified) }, true},
		{"recovery-verified", func() response { return in.requestRecovery(b, verified) }, true},
	}
	times := make([][]time.Duration, len(cases))
	for b.Loop() {
		round++
		// A new order each round, so that no case is always the one that
		// follows a slow one.
		for _, i := range rand.Perm(len(cases)) {
			c := cases[i]
			start := time.Now()
			got := c.call()
			times[i] = append(times[i], time.Since(start))
			wantStatus(b, got, http.StatusAccepted)
			if c.sends {
				in.smtp.next(b)
			}
		}
	}
	for i, c := range cases {
		slices.Sort(times[i])
		percentile := func(p int) float64 {
			return float64(times[i][(len(times[i])-1)*p/100].Microseconds()) / 1000
		}
		b.ReportMetric(percentile(50), c.name+"-p50-ms")
		b.ReportMetric(percentile(95), c.name+"-p95-ms")
	}
}
