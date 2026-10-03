-- Debezium must observe the completion update performed by the recovery
-- consumer. The legacy outbox has no primary key, so PostgreSQL's default
-- replica identity cannot publish UPDATE records for this table.
ALTER TABLE migration_fallback_outbox REPLICA IDENTITY FULL;
