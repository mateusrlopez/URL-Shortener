package links

import "time"

// SetClock replaces the clock of the expiration and of the cooldown, before any request.
func (m *Module) SetClock(now func() time.Time) { m.now = now }

// SetKeys replaces the source of keys, before any request.
func (m *Module) SetKeys(next func() (string, error)) { m.newKey = next }

// NewKey is the key generator.
var NewKey = newKey

// MaxKeyAttempts is the bound of the retries.
const MaxKeyAttempts = maxKeyAttempts
