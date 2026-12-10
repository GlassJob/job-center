-- 执行尝试记录派发时的游标，以及本次写回的游标。
ALTER TABLE `execution_attempts`
  ADD COLUMN `state_before` JSON NULL COMMENT '派发时 job_states.default 快照；NULL=这次尝试没有记录' AFTER `result`,
  ADD COLUMN `state_version` BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '派发时游标版本；0=当时没有游标' AFTER `state_before`,
  ADD COLUMN `state_after` JSON NULL COMMENT '本次 checkpoint 或 next_state 写回的游标' AFTER `state_version`;

ALTER TABLE `execution_attempts`
  ADD CONSTRAINT `ck_att_state_before` CHECK (`state_before` IS NULL OR JSON_TYPE(`state_before`) = 'OBJECT'),
  ADD CONSTRAINT `ck_att_state_after` CHECK (`state_after` IS NULL OR JSON_TYPE(`state_after`) = 'OBJECT');

-- 服务目录是全局树；任务目录属于某一个服务。名称在同一父目录下唯一。
-- scope_key / parent_key 由应用写入，避免生成列挡住外键。
CREATE TABLE IF NOT EXISTS `directories` (
  `id`          CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'UUID v7',
  `name`        VARCHAR(128) NOT NULL COMMENT '目录名，不含 /',
  `parent_id`   CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '父目录；NULL=根',
  `service_id`  CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT 'NULL=服务目录；非空=该服务的任务目录',
  `scope_key`   VARCHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '唯一约束用，空串表示服务目录',
  `parent_key`  VARCHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '唯一约束用，空串表示根',
  `created_at`  DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '创建时间 UTC',
  `updated_at`  DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最后更新时间 UTC',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_dir_name` (`scope_key`, `parent_key`, `name`),
  KEY `idx_dir_parent` (`parent_id`),
  KEY `idx_dir_service` (`service_id`),
  CONSTRAINT `fk_dir_parent` FOREIGN KEY (`parent_id`) REFERENCES `directories` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_dir_service` FOREIGN KEY (`service_id`) REFERENCES `services` (`id`) ON DELETE CASCADE ON UPDATE RESTRICT,
  CONSTRAINT `ck_dir_name` CHECK (`name` <> '' AND LOCATE('/', `name`) = 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='服务目录与任务目录';

ALTER TABLE `services`
  ADD COLUMN `directory_id` CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '所属服务目录；NULL=未归类' AFTER `description`,
  ADD KEY `idx_services_directory` (`directory_id`),
  ADD CONSTRAINT `fk_services_directory` FOREIGN KEY (`directory_id`) REFERENCES `directories` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT;

ALTER TABLE `jobs`
  ADD COLUMN `directory_id` CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '所属任务目录；NULL=未归类' AFTER `description`,
  ADD KEY `idx_jobs_directory` (`directory_id`),
  ADD CONSTRAINT `fk_jobs_directory` FOREIGN KEY (`directory_id`) REFERENCES `directories` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT;
