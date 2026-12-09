-- Keycloak keeps its realm, users and sessions in the same Postgres as the
-- OpenTDF platform, so one database dump backs up both.
CREATE DATABASE keycloak;
