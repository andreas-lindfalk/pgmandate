-- The proposals for one case, an agent's in the order made: whether a
-- proposal has a later attempt (mandate.has_later_attempt, 0023), and the
-- filters by case, with an agent or without one. The case comes before the
-- agent so that the inbox narrowed to a case alone seeks it too. Partial:
-- most proposals have no case reference, and every row
-- written before 0023 has none, so it builds at once.
--
-- Built without blocking proposals, so it is the only statement in its
-- file (docs/schema.md).
CREATE INDEX CONCURRENTLY IF NOT EXISTS proposals_case_idx ON mandate.proposals (tenant_id, case_ref, agent_id, created_at, id)
    WHERE case_ref IS NOT NULL;
