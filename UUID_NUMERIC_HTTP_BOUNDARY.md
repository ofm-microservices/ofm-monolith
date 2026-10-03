# UUID to numeric HTTP boundary

The API v2 boundary accepts UUIDv7 identifiers produced by microservices while
the monolith repositories continue to use numeric IDs. `NumericIDBoundary` is
installed before the v2 routes and normalizes path parameters, ID-like query
values, and nested JSON request fields before a handler executes.

For each request it collects and deduplicates UUIDs, then performs one batch
query against `migration_id_mapping`. Typed fields such as `gig_id`,
`order_id` and `user_id` are matched against their owning `entity_type`; generic
`id` fields are accepted only when the UUID mapping is unambiguous. Numeric
values are passed through without a database lookup.

JSON responses are reverse-mapped with one batch query as well. Unknown UUIDs
return `400`, and mapping database failures return `503`; neither is exposed
as a repository-generated `500`.

The batch contract is covered by `numeric_id_test.go` and the request boundary
helpers by `id_boundary_test.go`.
