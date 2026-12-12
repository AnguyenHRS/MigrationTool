-- Block grid: today's Blocks_Inventory.csv, one row per block, room type and night.
-- The columns are proven by the saved CSV header (ALLOTMENT_DETAIL); the date filter is a
-- [Guess]. Binds: :resort, :business_date.
SELECT allotment_header_id, allotment_detail_id, resort, allotment_code, room_category,
       allotment_date, to_sell, sold, released, balance,
       rate_amount_1, rate_amount_2, rate_amount_3, rate_amount_4
  FROM allotment_detail
 WHERE resort = :resort
   AND allotment_date >= :business_date
