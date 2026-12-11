-- Admin API clients: per-service job_code allowlist (NULL = unrestricted).
ALTER TABLE `clients`
  ADD COLUMN `allowed_jobs` JSON NULL COMMENT '任务级资源绑定；NULL=不限制；[{service_id, job_codes}]；条目 job_codes NULL=该服务全部任务' AFTER `scopes`,
  ADD CONSTRAINT `ck_clients_allowed_jobs` CHECK (`allowed_jobs` IS NULL OR JSON_TYPE(`allowed_jobs`) = 'ARRAY');
