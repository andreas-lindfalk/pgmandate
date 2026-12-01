-- The guards are PL/pgSQL, which resolves the names in a function's body
-- when it runs, through the search path of the session that fires it. 0001
-- left that path to the session, and a session of the application role
-- chooses its own. Two things followed, found by attacking the privilege
-- model from the application role:
--
-- A temporary table named pg_class, with pg_temp put ahead of pg_catalog,
-- needs no right at all. forbid_change and sign_in_links_guard read
-- pg_class unqualified to ask whether the current user owns the table, so
-- with the purge setting on (any role may set it) they let a delete
-- through: a DELETE right granted by mistake removed log events after all,
-- and the right the app role does have deleted any tenant's sign-in links.
--
-- A role that may create a schema could put an operator of its own, such
-- as <> on text, ahead of pg_catalog's, and the guard's "already decided"
-- never fired: a decided proposal was opened again.
--
-- Every trigger function in the schema now runs with a fixed path:
-- pg_catalog first, then the schema itself, and the temporary schema last,
-- where it can shadow nothing. So does every other PL/pgSQL function, such
-- as the condition's evaluator and the plan's check, which a CHECK
-- constraint calls in the session that writes the row; PL/pgSQL is never
-- inlined, so a fixed path costs it nothing. SQL functions are left as
-- they are, since a fixed path would stop a policy inlining them, and
-- functions that run with their owner's rights keep the path they set. A
-- function made or replaced later must say the same (SET search_path); a
-- test fails on one that does not.
DO $$
DECLARE
    f regprocedure;
BEGIN
    FOR f IN
        SELECT p.oid::regprocedure FROM pg_catalog.pg_proc p
        WHERE p.pronamespace = 'mandate'::regnamespace AND NOT p.prosecdef
            AND (p.prorettype = 'pg_catalog.trigger'::regtype
                OR p.prolang = (SELECT l.oid FROM pg_catalog.pg_language l WHERE l.lanname = 'plpgsql'))
    LOOP
        EXECUTE format('ALTER FUNCTION %s SET search_path = pg_catalog, mandate, pg_temp', f);
    END LOOP;
END
$$;
