ALTER TABLE `instance_jobs`
  DROP CHECK `ck_ij_timeout`,
  DROP CHECK `ck_ij_compensation`,
  DROP CHECK `ck_ij_data_scope`,
  DROP COLUMN `declared_timeout_seconds`,
  DROP COLUMN `declared_cancellable`,
  DROP COLUMN `declared_compensation`,
  DROP COLUMN `declared_data_scope`,
  DROP COLUMN `declared_timezone`;

ALTER TABLE `schedules` DROP CHECK `ck_sch_timeout`;
ALTER TABLE `schedules`
  MODIFY COLUMN `timeout_seconds` INT UNSIGNED NOT NULL DEFAULT 300 COMMENT '本计划执行超时秒数（1～604800），覆盖 Job 默认',
  ADD CONSTRAINT `ck_sch_timeout` CHECK (`timeout_seconds` BETWEEN 1 AND 604800);

ALTER TABLE `jobs`
  DROP CHECK `ck_jobs_compensation`,
  DROP CHECK `ck_jobs_data_scope`,
  DROP CHECK `ck_jobs_timeout`;

ALTER TABLE `jobs`
  DROP COLUMN `compensation`,
  DROP COLUMN `data_scope`,
  MODIFY COLUMN `default_timeout_seconds` INT UNSIGNED NOT NULL DEFAULT 300 COMMENT '默认超时秒数（1～604800）；调度未覆盖时使用',
  MODIFY COLUMN `executor_cron_priority` TINYINT(1) NOT NULL DEFAULT 0 COMMENT '1=在线实例声明一致时可覆盖 default 排班 cron；0=只初始化不覆盖；仅 Admin 可改，注册不写',
  ADD CONSTRAINT `ck_jobs_timeout` CHECK (`default_timeout_seconds` BETWEEN 1 AND 604800);
