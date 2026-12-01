-- The schema's level: the number of its newest migration. A server checks
-- at start that the database is not older than it, rather than starting
-- and failing every write against functions that are not there yet. Every
-- migration from here on replaces this with its own number; a test holds
-- it to the newest file.
CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 13';
GRANT EXECUTE ON FUNCTION mandate.schema_level() TO mandate_app;
