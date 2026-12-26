-- @deferred course: cover_key@0046
-- 封面是平台媒资；历史课程保持 NULL，不改历史建表迁移。
ALTER TABLE course ADD COLUMN cover_key TEXT;
-- 与 PostgreSQL 同义的待审结论唯一性约束。
CREATE UNIQUE INDEX IF NOT EXISTS uq_course_cover_review ON audit_log (CAST(json_extract(after, '$.review_id') AS INTEGER)) WHERE action = 'course.cover_review';
