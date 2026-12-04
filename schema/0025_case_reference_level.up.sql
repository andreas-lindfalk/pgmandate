-- The level after the index of 0024, which cannot set it, being built
-- outside a transaction (docs/schema.md).
CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 25';
