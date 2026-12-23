-- name: GetThing :one
SELECT * FROM proof_things WHERE id = $1;
