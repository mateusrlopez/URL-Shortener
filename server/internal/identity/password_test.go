package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// AC-AUT-13: Argon2id, with a new salt each time and the parameters in the
// stored value.
func TestPasswordHash(t *testing.T) {
	h := newHasher()
	first, err := h.hash(t.Context(), password)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	second, err := h.hash(t.Context(), password)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if first == second {
		t.Error("two hashes of one password are equal: the salt is not random")
	}
	parts := strings.Split(first, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" || parts[3] != "m=19456,t=2,p=1" ||
		len(parts[4]) != 22 || len(parts[5]) != 43 {
		t.Errorf("hash = %q", first)
	}
	for value, want := range map[string]bool{password: true, password + " ": false, "": false} {
		if ok, err := h.verify(t.Context(), first, value); err != nil || ok != want {
			t.Errorf("verify(%q) = %v, %v; want %v", value, ok, err, want)
		}
	}
	// Made with other parameters, by the reference implementation of Argon2:
	// echo -n password | argon2 somesalt -id -t 2 -m 16 -p 1
	const older = "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ$CTFhFdXPJO1aFaMaO6Mm5c8y7cJHAph8ArZWb2GRPPc"
	if ok, err := h.verify(t.Context(), older, "password"); err != nil || !ok {
		t.Errorf("verify with the parameters of the hash = %v, %v", ok, err)
	}

	for _, bad := range []string{
		"", "password", "$argon2i$v=19$m=19456,t=2,p=1$c29tZXNhbHQ$AAAAAAAAAAAAAAAAAAAAAA",
		strings.Replace(first, "v=19", "v=16", 1),
		strings.Replace(first, "t=2", "t=0", 1),
		strings.Replace(first, "p=1", "p=0", 1),
		strings.Replace(first, parts[4], "!", 1),
		strings.Replace(first, parts[5], "", 1),
	} {
		if ok, err := h.verify(t.Context(), bad, password); ok || !errors.Is(err, errBadHash) {
			t.Errorf("verify(%q) = %v, %v; want errBadHash", bad, ok, err)
		}
	}
}

// Only so many computations run at once, and the others do not wait forever.
func TestHashingIsLimited(t *testing.T) {
	h := newHasher()
	h.wait = time.Millisecond
	for range maxHashing {
		h.slots <- struct{}{}
	}
	if _, err := h.hash(t.Context(), password); !errors.Is(err, errBusy) {
		t.Errorf("hash with every turn taken = %v, want errBusy", err)
	}
	h.wait = waitLimit
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.hash(canceled, password); !errors.Is(err, context.Canceled) {
		t.Errorf("hash of a canceled request = %v", err)
	}
	<-h.slots
	if _, err := h.hash(t.Context(), password); err != nil {
		t.Errorf("hash with a free turn = %v", err)
	}
}

// AC-AUT-03: a request that gives up answers the same whether or not the email
// has an account.
func TestSignUpWhenHashingIsBusy(t *testing.T) {
	in := newInstance(t, nil)
	wantStatus(t, in.signUp(t, "person@example.com", password), http.StatusAccepted)
	in.module.hasher.wait = time.Millisecond
	for range maxHashing {
		in.module.hasher.slots <- struct{}{}
	}

	existing := in.signUp(t, "person@example.com", password)
	unknown := in.signUp(t, "new@example.com", password)

	wantProblem(t, existing, http.StatusServiceUnavailable, problem.ProblemCodeInternalError)
	if visible(existing) != visible(unknown) {
		t.Errorf("responses differ:\n%s\n%s", visible(existing), visible(unknown))
	}
	if n := in.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("accounts = %d, want 1", n)
	}
}

// BenchmarkHashPassword gives the time and the memory of one computation.
func BenchmarkHashPassword(b *testing.B) {
	h := newHasher()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := h.hash(b.Context(), password); err != nil {
			b.Fatal(err)
		}
	}
}
