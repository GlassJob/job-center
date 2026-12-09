-- 相对 v0.1.4：执行器 Cron 默认允许覆盖、声明时区、任务特征与超时。0 表示不超时。
ALTER TABLE `jobs`
  MODIFY COLUMN `executor_cron_priority` TINYINT(1) NOT NULL DEFAULT 1 COMMENT '1=在线实例声明一致时可覆盖 default 排班 cron；0=只初始化不覆盖；新任务默认 1，仅 Admin 可改，注册不写';

UPDATE `jobs` SET `executor_cron_priority` = 1 WHERE `executor_cron_priority` = 0;

ALTER TABLE `instance_jobs`
  ADD COLUMN `declared_timezone` VARCHAR(64) CHARACTER SET ascii NULL COMMENT '该实例最近一次注册上报的 default_timezone；未声明则为 NULL' AFTER `declared_cron`;

ALTER TABLE `jobs`
  ADD COLUMN `data_scope` VARCHAR(16) CHARACTER SET ascii NULL COMMENT '数据范围：full|incremental|mixed；NULL=未声明' AFTER `description`,
  ADD COLUMN `compensation` VARCHAR(16) CHARACTER SET ascii NULL COMMENT '补偿：none|builtin；NULL=未声明' AFTER `data_scope`,
  MODIFY COLUMN `default_timeout_seconds` INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '默认超时秒数；0=不超时；上限 604800';

ALTER TABLE `jobs` DROP CHECK `ck_jobs_timeout`;
ALTER TABLE `jobs`
  ADD CONSTRAINT `ck_jobs_timeout` CHECK (`default_timeout_seconds` <= 604800),
  ADD CONSTRAINT `ck_jobs_data_scope` CHECK (`data_scope` IS NULL OR `data_scope` IN ('full','incremental','mixed')),
  ADD CONSTRAINT `ck_jobs_compensation` CHECK (`compensation` IS NULL OR `compensation` IN ('none','builtin'));

ALTER TABLE `schedules`
  MODIFY COLUMN `timeout_seconds` INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '本计划执行超时秒数；0=不超时；上限 604800';

ALTER TABLE `schedules` DROP CHECK `ck_sch_timeout`;
ALTER TABLE `schedules`
  ADD CONSTRAINT `ck_sch_timeout` CHECK (`timeout_seconds` <= 604800);

ALTER TABLE `instance_jobs`
  ADD COLUMN `declared_data_scope` VARCHAR(16) CHARACTER SET ascii NULL COMMENT '该实例上报的数据范围；NULL=未声明' AFTER `declared_timezone`,
  ADD COLUMN `declared_compensation` VARCHAR(16) CHARACTER SET ascii NULL COMMENT '该实例上报的补偿方式；NULL=未声明' AFTER `declared_data_scope`,
  ADD COLUMN `declared_cancellable` TINYINT(1) NULL COMMENT '该实例是否声明可取消；NULL=未声明' AFTER `declared_compensation`,
  ADD COLUMN `declared_timeout_seconds` INT UNSIGNED NULL COMMENT '该实例上报的超时秒数；NULL=尚未再次注册，不参与投票；0=不超时' AFTER `declared_cancellable`;

ALTER TABLE `instance_jobs`
  ADD CONSTRAINT `ck_ij_data_scope` CHECK (`declared_data_scope` IS NULL OR `declared_data_scope` IN ('full','incremental','mixed')),
  ADD CONSTRAINT `ck_ij_compensation` CHECK (`declared_compensation` IS NULL OR `declared_compensation` IN ('none','builtin')),
  ADD CONSTRAINT `ck_ij_timeout` CHECK (`declared_timeout_seconds` IS NULL OR `declared_timeout_seconds` <= 604800);
