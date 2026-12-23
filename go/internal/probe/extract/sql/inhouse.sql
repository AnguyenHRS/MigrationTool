-- In-house reservations: the hotel's In-house reservation report query (user, 2026-12-14).
-- The report wrote RESV_STATUS='CHECKED IN' and RESV_STATUS='DUE OUT', which no row can match;
-- the user chose IN ('CHECKED IN', 'DUE OUT') (2026-12-14). Guest columns are left out by the probe.
-- No binds.
SELECT resort, resv_name_id, confirmation_no, computed_resv_status, resv_status, arrival, departure,
       payment_method, guest_name, guest_first_name, adults, children, share_amount,
       company_name, travel_agent_name, group_name, rate_code, block_code, room_category_label,
       booked_room_category_label, room, share_id, share_yn
  FROM reservation_general_view
 WHERE resv_status IN ('CHECKED IN', 'DUE OUT')
