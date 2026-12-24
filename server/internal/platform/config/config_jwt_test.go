package config

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestLoadRequiresAJWTSecretOf32Bytes(t *testing.T) {
	for name, value := range map[string]string{
		"empty":    "",
		"31 bytes": "Zq9recognizable7Pw-0123456789ab",
	} {
		_, err := Load(env(map[string]string{"DATABASE_URL": databaseURL, "JWT_SECRET": value}))
		var invalid *Error
		if !errors.As(err, &invalid) || len(invalid.Problems) != 1 ||
			!strings.HasPrefix(invalid.Problems[0], "JWT_SECRET is required") {
			t.Errorf("%s: error = %v", name, err)
			continue
		}
		if value != "" && strings.Contains(err.Error(), value) {
			t.Errorf("%s: error prints the value: %v", name, err)
		}
	}
	// Unset, without the value that env would give.
	_, err := Load(func(name string) (string, bool) {
		switch name {
		case "DATABASE_URL":
			return databaseURL, true
		case "REDIS_CACHE_ADDR":
			return redisAddr, true
		}
		return "", false
	})
	if err == nil || !strings.Contains(err.Error(), "JWT_SECRET") {
		t.Errorf("unset: error = %v", err)
	}

	// Bytes count, not characters: 16 of two bytes each.
	cfg, err := Load(env(map[string]string{"DATABASE_URL": databaseURL, "JWT_SECRET": strings.Repeat("é", 16)}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if printed := fmt.Sprintf("%v %+v %#v", cfg, cfg, cfg); strings.Contains(printed, "é") {
		t.Errorf("the configuration prints the secret: %s", printed)
	}
}
