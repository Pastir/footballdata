-- 011_enable_multimarket_odds.sql
-- Расширяем фильтр рынков для upsertOdds в provider_endpoints:
--   1  = Fulltime Result (1X2)
--   2  = Double Chance (1X / X2 / 12)
--   14 = Both Teams To Score (BTTS)
--   80 = Goals Over/Under (ТБ/ТМ 2.5 и др.)
--   4  = Match Goals (альтернативный маркет тоталов у части букмекеров)

UPDATE provider_endpoints
SET additional = '{"filters": "bookmakers:2,25679340,150,187,271057091,80,7;markets:1,2,14,80,4", "include": "odds"}'::jsonb
WHERE provider_id = 2
  AND task_name = 'upsertOdds';
