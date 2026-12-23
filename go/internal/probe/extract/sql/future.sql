-- Future reservations: the hotel's Future Reservation report query (user, 2026-12-14), with the
-- arrival date set to the V5 business date. pms_p.initialize has set the hotel for the session,
-- so the view returns that hotel only.
-- The guest, company, agent, group and payment columns are selected as in the report but the
-- probe leaves them out of the CSV and probe.db: the migration tool never reads them.
-- Binds: :business_date.
SELECT resort, resv_name_id, confirmation_no, computed_resv_status, resv_status, arrival, departure,
       payment_method, guest_name, guest_first_name, adults, children, share_amount,
       company_name, travel_agent_name, group_name, rate_code, block_code, room_category_label,
       booked_room_category_label, room
  FROM reservation_general_view
 WHERE arrival >= :business_date
