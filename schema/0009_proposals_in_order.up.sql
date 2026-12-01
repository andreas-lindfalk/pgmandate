-- Trying a draft mandate reads a tenant's proposals in the order they were
-- made, a page at a time (docs/design-trying.md). Without this index, each
-- page of a draft for every agent scans and sorts all the tenant's
-- proposals, so a long record took time that grew with its square.

CREATE INDEX proposals_order_idx ON mandate.proposals (tenant_id, created_at, id);
