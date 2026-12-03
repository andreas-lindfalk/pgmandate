CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 18';

ALTER TABLE mandate.mandates DROP COLUMN at_most;
DROP FUNCTION mandate.valid_at_most(jsonb);
DROP TRIGGER proposals_key ON mandate.proposals;
DROP FUNCTION mandate.proposals_key();
ALTER TABLE mandate.proposals DROP COLUMN key_value, DROP COLUMN key_field;
DROP FUNCTION mandate.key_of(text, jsonb);
ALTER TABLE mandate.actions DROP COLUMN per_key_window_seconds, DROP COLUMN per_key_count, DROP COLUMN key_field;
