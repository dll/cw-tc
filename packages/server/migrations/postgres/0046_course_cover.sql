-- @deferred course: cover_key@0046
-- 封面是平台媒资；历史课程保持 NULL，不改历史建表迁移。
ALTER TABLE course ADD COLUMN cover_key TEXT;
-- 同一候审操作只允许一条结论；after.review_id 在两种方言均以整数表达。
CREATE UNIQUE INDEX IF NOT EXISTS uq_course_cover_review ON audit_log (((after->>'review_id')::bigint)) WHERE action = 'course.cover_review';
