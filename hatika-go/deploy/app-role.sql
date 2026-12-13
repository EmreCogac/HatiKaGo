-- Least-privileged role for the API. In production the app refuses to start as a superuser.
-- Run once, as the admin role, after "migrate up". Set your own password first.
CREATE ROLE app LOGIN PASSWORD 'change-me';

GRANT USAGE ON SCHEMA public TO app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO app;

-- The audit log is append-only.
REVOKE UPDATE, DELETE ON audit_log FROM app;

-- Tables created by later migrations (run by this same admin role).
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO app;
