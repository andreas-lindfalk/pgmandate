CREATE OR REPLACE FUNCTION mandate.schema_level() RETURNS int
LANGUAGE sql IMMUTABLE AS 'SELECT 22';

DROP FUNCTION mandate.has_later_attempt(uuid, uuid, text, text, timestamptz, uuid, timestamptz);
DROP TRIGGER proposals_case_ref ON mandate.proposals;
DROP FUNCTION mandate.proposals_case_ref();
ALTER TABLE mandate.proposals DROP COLUMN case_ref;
