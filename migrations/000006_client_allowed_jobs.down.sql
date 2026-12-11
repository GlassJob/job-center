ALTER TABLE `clients`
  DROP CHECK `ck_clients_allowed_jobs`,
  DROP COLUMN `allowed_jobs`;
