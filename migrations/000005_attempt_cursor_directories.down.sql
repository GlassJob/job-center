ALTER TABLE `jobs` DROP FOREIGN KEY `fk_jobs_directory`, DROP KEY `idx_jobs_directory`, DROP COLUMN `directory_id`;
ALTER TABLE `services` DROP FOREIGN KEY `fk_services_directory`, DROP KEY `idx_services_directory`, DROP COLUMN `directory_id`;
DROP TABLE IF EXISTS `directories`;

ALTER TABLE `execution_attempts`
  DROP CHECK `ck_att_state_after`,
  DROP CHECK `ck_att_state_before`,
  DROP COLUMN `state_after`,
  DROP COLUMN `state_version`,
  DROP COLUMN `state_before`;
