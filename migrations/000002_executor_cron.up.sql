-- 执行器声明的 default_cron 与 Job 级覆盖开关（实际调度仍只认 schedules）
ALTER TABLE `jobs`
  ADD COLUMN `executor_cron_priority` TINYINT(1) NOT NULL DEFAULT 0 COMMENT '1=在线实例声明一致时可覆盖 default 排班 cron；0=只初始化不覆盖；仅 Admin 可改，注册不写' AFTER `last_registered_at`,
  ADD COLUMN `executor_declared_cron` VARCHAR(128) NULL COMMENT '在线实例声明一致时的 default_cron；不一致或无声明则为 NULL' AFTER `executor_cron_priority`,
  ADD COLUMN `executor_cron_conflict` TINYINT(1) NOT NULL DEFAULT 0 COMMENT '1=在线实例声明的 default_cron 不一致' AFTER `executor_declared_cron`;

ALTER TABLE `instance_jobs`
  ADD COLUMN `declared_cron` VARCHAR(128) NULL COMMENT '该实例最近一次注册上报的 default_cron；未声明则为 NULL' AFTER `max_concurrency`;
