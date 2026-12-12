-- Future reservations: today's Future_Reservation.csv without the guest columns.
-- The select list is proven by the saved CSV headers; the WHERE clause is a [Guess]: replace
-- this file with the hotel's own SQL (PROBE_QUERY_DIR) when it differs.
-- Guest columns (names, company, agent, group, payment) are never selected: the tool does not
-- read them, and the probe drops any column it does not know.
-- Binds: :resort, :business_date.
SELECT resort, resv_name_id, confirmation_no, computed_resv_status, resv_status,
       arrival, departure, adults, children, share_amount,
       rate_code, block_code, room_category_label, booked_room_category_label, room
  FROM reservation_general_view
 WHERE resort = :resort
   AND resv_status IN ('RESERVED', 'PROSPECT', 'WAITLIST')
   AND arrival >= :business_date
