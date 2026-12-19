-- Executed by the official PostgreSQL image only on a new volume.
\getenv app_password SEATS_PASSWORD
CREATE ROLE seats LOGIN PASSWORD :'app_password';
GRANT CREATE ON SCHEMA public TO seats;
