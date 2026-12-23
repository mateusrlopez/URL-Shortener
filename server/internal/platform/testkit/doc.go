// Package testkit gives integration tests a real PostgreSQL and real Redis, in
// containers. Only test files import it.
//
//	func TestSomething(t *testing.T) {
//		db := testkit.Postgres(t)       // migrated database: db.DSN, db.Pool
//		cache := testkit.RedisCache(t)  // evicts keys: cache.Addr, cache.Client
//		state := testkit.RedisState(t)  // noeviction and append-only file
//		...
//	}
//
// Everything is removed when the test ends. A test without Docker fails, it
// never skips.
//
// Isolation does not depend on the test. Every call returns a database or a
// Redis server that no other running test holds, so t.Parallel, FLUSHALL,
// scripts and streams are safe. A test must not leave goroutines that still use
// them after it returns. A Redis server that a test leaves connected to, or
// whose configuration or ACLs it changed, is not reused.
//
// PostgreSQL is different in one thing: roles and server settings (CREATE
// ROLE, ALTER ROLE, ALTER SYSTEM) belong to the server, which the tests of a
// process share. A test that changes them uses DedicatedPostgres.
//
// Containers publish their ports on 127.0.0.1 only.
//
// The limit on parallel tests is the -parallel flag of go test, GOMAXPROCS by
// default: beyond it, tests wait for a turn. Each test process has one
// PostgreSQL container, which accepts 500 connections in total and refuses more
// with "too many clients". Redis has one container for each server in use at
// the same time, kept for the next test.
//
// A test that stops, pauses or restarts a server asks for one of its own, with
// DedicatedPostgres, DedicatedRedisCache or DedicatedRedisState. Right after a
// restart, a pgx pool may fail its first calls, while it drops the connections
// that the stop ended.
//
// The testcontainers reaper removes the containers after the run, also after a
// panic, a timeout or an interruption.
package testkit
