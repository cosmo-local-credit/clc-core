-- PostGIS for spatial queries. Operators install it on deployed databases
-- before this migration reaches them, so there it is a no-op; a fresh database
-- gets it here. Without PostGIS on the server this fails with 'extension
-- "postgis" is not available' and Core does not start.
--
-- Swap to the PostGIS image on the same base as the one that wrote the data
-- directory: postgis/postgis:18-3.7-alpine for postgres:18-alpine,
-- postgis/postgis:18-3.7 for postgres:18. Moving a data directory between the
-- Alpine and Debian images starts cleanly but corrupts text indexes.
CREATE EXTENSION IF NOT EXISTS postgis;
