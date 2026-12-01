ALTER TABLE `instance_jobs` DROP COLUMN `declared_cron`;
ALTER TABLE `jobs`
  DROP COLUMN `executor_cron_conflict`,
  DROP COLUMN `executor_declared_cron`,
  DROP COLUMN `executor_cron_priority`;
