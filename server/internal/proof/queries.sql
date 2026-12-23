-- name: GetThing :one
SELECT id, name FROM proof_things WHERE id = $1;
