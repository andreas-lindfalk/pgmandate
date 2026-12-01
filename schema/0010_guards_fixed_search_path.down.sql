-- The fixed paths stay. Going back to the session's path would bring back
-- what 0010 closed (a temporary pg_class, an operator of a role's own), and
-- a fixed path is as right on the schema before 0010 as after it.
SELECT 1;
