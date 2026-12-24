// Package postgres opens and closes the connection pools, and documents how a
// module reaches PostgreSQL.
//
// # Time limits
//
// A module receives a *pgxpool.Pool and passes it the context of the request.
// Each pool applies its own limit to each step, so a module cannot forget it.
// Pool.Ping is the exception, below.
//
//   - Waiting for a connection, which includes opening one, takes at most the
//     limit.
//   - Each statement (query, exec, batch, copy, prepare) is canceled by
//     PostgreSQL after the limit (statement_timeout). The error is a
//     *pgconn.PgError with code 57014, and the connection stays usable.
//   - If PostgreSQL does not answer at all, the client gives up 250 ms after the
//     limit, asks the server to cancel and drops the connection. The error
//     matches context.DeadlineExceeded. For Query, this covers reading the rows.
//
// COMMIT, explicit or the implicit one of a statement outside a transaction, is
// bounded only by the client: PostgreSQL stops the statement timer before it
// commits. A commit that ends in context.DeadlineExceeded may or may not have
// taken effect.
//
// Pool.Ping is not bounded when the server is silent: pass it a context with a
// deadline.
//
// The limit is per step and not per operation: a transaction, which is several
// statements, may take longer than one limit, while the client counts a whole
// batch or copy as one step. A module that needs a bound on the whole operation
// uses context.WithTimeout, which can only shorten what the pool allows.
//
// # Queries
//
// sqlc turns the SQL of a module into Go. Each module that has queries holds,
// in internal/<module>/ or in one of its packages, internal/<module>/<package>/
// (as metrics/store does, and then schema below is ../../../migrations):
//
//	internal/<module>/sqlc.yaml       its configuration, found by make generate
//	internal/<module>/queries.sql     its queries
//	internal/<module>/internal/db/    generated, only the module can import it
//
// Nothing else has to change for a new module. make generate first removes every
// file that sqlc generated under server/internal, so nothing stale survives, and
// no hand-written file belongs in internal/db. Its configuration is this one,
// with no other options:
//
//	version: "2"
//	sql:
//	  - engine: postgresql
//	    # The migrations of every module. sqlc reads only the Up part of each.
//	    schema: ../../migrations
//	    queries: queries.sql
//	    gen:
//	      go:
//	        package: db
//	        out: internal/db
//	        sql_package: pgx/v5
//	        # Only the tables that the queries use get a model: the module's own.
//	        omit_unused_structs: true
//	        # A nullable column is a pointer, such as *string.
//	        emit_pointers_for_null_types: true
//	        overrides:
//	          # A column declared timestamptz.
//	          - db_type: timestamptz
//	            go_type: time.Time
//	          - db_type: timestamptz
//	            nullable: true
//	            go_type:
//	              type: time.Time
//	              pointer: true
//	          # The same type, declared timestamp with time zone.
//	          - db_type: pg_catalog.timestamptz
//	            go_type: time.Time
//	          - db_type: pg_catalog.timestamptz
//	            nullable: true
//	            go_type:
//	              type: time.Time
//	              pointer: true
//
// A query in queries.sql carries its name and how many rows it returns:
//
//	-- name: GetThing :one
//	SELECT id, created_at FROM things WHERE id = $1;
//
// The module then calls db.New(pool).GetThing(ctx, id), or
// db.New(pool).WithTx(tx) inside a transaction.
package postgres
