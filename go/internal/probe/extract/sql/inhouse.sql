-- In-house reservations: today's Inhouse.csv (adds the share columns), no guest columns.
-- [Guess] the status filter ('CHECKED IN'): replace with the hotel's own SQL when it differs.
-- Binds: :resort.
SELECT resort, resv_name_id, confirmation_no, computed_resv_status, resv_status,
       arrival, departure, adults, children, share_amount,
       rate_code, block_code, room_category_label, booked_room_category_label, room,
       share_id, shared_yn
  FROM reservation_general_view
 WHERE resort = :resort
   AND resv_status = 'CHECKED IN'
