CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 16';

DROP FUNCTION mandate.health_counts();
DROP INDEX mandate.attestations_answered_idx;
DROP INDEX mandate.deliveries_trouble_idx;
