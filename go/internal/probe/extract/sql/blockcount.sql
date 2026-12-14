-- Active blocks: the hotel's Allotment report count (user, 2026-12-14). The booking statuses to
-- leave out differ per hotel and come from PROBE_BLOCK_EXCLUDE (e.g. CXL,LOS,DEN or
-- LOS,CITY,MERC,CXLD,REFU,WAIT); :block_exclude is replaced by that list.
-- One row, one number. Binds: :business_date.
SELECT COUNT(*)
  FROM allotment$header
 WHERE TRUNC(end_date) >= :business_date
   AND booking_status NOT IN (:block_exclude)
