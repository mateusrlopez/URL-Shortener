package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// AC-EVT-09: the routine that removes events runs every hour by default.
func TestLoadPartitionInterval(t *testing.T) {
	for value, want := range map[string]time.Duration{"": time.Hour, "1s": time.Second, "24h": 24 * time.Hour} {
		vars := map[string]string{"DATABASE_URL": databaseURL}
		if value != "" {
			vars["EVENTS_PARTITION_INTERVAL"] = value
		}
		cfg, err := Load(env(vars))
		if err != nil {
			t.Fatalf("Load with %q: %v", value, err)
		}
		if cfg.PartitionInterval != want {
			t.Errorf("with %q: PartitionInterval = %s, want %s", value, cfg.PartitionInterval, want)
		}
	}
}

// An interval that is invalid prevents the startup.
func TestLoadRejectsPartitionInterval(t *testing.T) {
	const secret = "s3cr3t-value"
	for _, value := range []string{"", "0", "-1h", "999ms", "25h", "1", secret} {
		_, err := Load(env(map[string]string{"DATABASE_URL": databaseURL, "EVENTS_PARTITION_INTERVAL": value}))

		var invalid *Error
		if !errors.As(err, &invalid) {
			t.Errorf("%q: error = %v, want *Error", value, err)
			continue
		}
		if len(invalid.Problems) != 1 || !strings.HasPrefix(invalid.Problems[0], "EVENTS_PARTITION_INTERVAL ") {
			t.Errorf("%q: problems = %q", value, invalid.Problems)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error prints the value: %v", err)
		}
	}
}
