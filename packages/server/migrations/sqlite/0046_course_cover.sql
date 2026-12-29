-- 课程封面（PRD §7.2 / 数据字典 course 表补列）：
-- cover_key 存相对 ContentDir 的封面图路径，空串表示未设置，由管理端上传写入。
-- SQLite 的 ALTER TABLE ADD COLUMN 不支持 IF NOT EXISTS，幂等由 schema_migrations 记录保证。
ALTER TABLE course ADD COLUMN cover_key TEXT NOT NULL DEFAULT '';
-- 只给已设置封面的行建索引，避免空白值占用索引空间。
CREATE INDEX IF NOT EXISTS idx_course_cover ON course(cover_key) WHERE cover_key <> '';
