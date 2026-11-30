DROP TRIGGER proposals_decision_has_verdict ON mandate.proposals;
DROP FUNCTION mandate.decision_has_verdict();
DROP TABLE mandate.verdicts;
DROP FUNCTION mandate.verdicts_guard();
ALTER TABLE mandate.actions DROP COLUMN fields;
DROP FUNCTION mandate.valid_fields(jsonb);
DROP FUNCTION mandate.valid_field_link(text);
DROP FUNCTION mandate.valid_field_path(text);
