-- 最近一次注册被拒绝的任务（以及警告）。下次注册没有拒绝、也没有警告时写成 NULL。
ALTER TABLE `instances`
  ADD COLUMN `register_issues` JSON NULL COMMENT '最近一次注册的拒绝与警告；无则 NULL' AFTER `metadata`;
