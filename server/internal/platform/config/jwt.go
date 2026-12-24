package config

// minJWTSecretBytes is the size of the output of HS256, below which the key is
// weaker than the signature.
const minJWTSecretBytes = 32

// loadJWTSecret reads JWT_SECRET, which has no default. Every instance needs the
// same one.
func loadJWTSecret(lookup func(string) (string, bool), invalid func(name, rule string)) Secret {
	value, _ := lookup("JWT_SECRET")
	if len(value) < minJWTSecretBytes {
		invalid("JWT_SECRET", "is required and must have at least 32 bytes")
	}
	return NewSecret(value)
}
