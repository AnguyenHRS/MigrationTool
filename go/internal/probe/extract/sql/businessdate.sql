-- V5 business date of the resort, read before every extract (closes risk finding F-05).
-- [Guess] table and column names (BUSINESSDATE, STATE = 'OPEN'): check with DESCRIBE on a V5
-- test schema, or replace this file with the hotel's own query (PROBE_QUERY_DIR).
-- One row, one column. Binds: :resort.
SELECT business_date
  FROM businessdate
 WHERE resort = :resort
   AND state = 'OPEN'
