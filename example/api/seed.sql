CREATE TABLE jobs (id integer PRIMARY KEY, value integer NOT NULL);
INSERT INTO jobs SELECT i, i FROM generate_series(1, 100) AS i;
