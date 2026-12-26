# 课程封面字段技术裁决（t_e5bcf292）

结论：Conditional，建议落地为可选的平台管理封面，先冻结以下数据与接口契约，再由 PROJ 排期、PM 更新需求口径、DEV 实现、QA 签质量结论。此文是决策交接，不等同于对现有契约文件的变更批准或生产迁移批准。

## 核实事实（当前工作树 main，6608dfd）

- PRD §7.10 基础课程设置提及“封面”（`docs/PRD-第三课堂-v2.md:2216`）；API §2.2 的 `/courses`、`/courses/{code}` 未列封面字段（`docs/API接口参考-v1.md:191-202`）；字典 `course` §3.2 无封面列（`docs/数据字典-v1.md:212-248`）。
- 实际 PG、SQLite `0003_catalog.sql` 的 `course` 均无封面列，`@deferred course` 也无此列（两套文件的 18-56 行）。公开列表、详情各自显式 SELECT 并构造白名单响应，目前不返回封面（`packages/server/internal/api/course_list.go:100-135`、`course_detail.go:15-31`）。管理列表和教师列表也是显式列（`admin_courses.go:41-82`、`teacher.go:17-37`）。
- `operation_slot.image_url` 是运营位字段（`docs/数据字典-v1.md:1166`），不能当作每门课程的封面；`docs/课程导入-v1.md:29` 的 `cover.png` 是课件 HTML 内资源示例，并非课程封面清单字段。
- 上游 `sync.Course` 解析的字段没有封面（`packages/server/internal/sync/sync.go:27-37`），课程 upsert 更新列也没有封面（同文件 205-217 行）。因此课程封面应由平台独立维护，不应参与上游只读覆盖；还须验证同步前后该字段不变。
- 字典 §8 列出 0001~0019 及后续条目，实际本仓库两套迁移已存在至 `0045_batch_job.sql`。`packages/server/migrations/README.md:76-79` 规定已执行迁移只增不改；`docs/数据字典-v1.md:1314-1320` 说明两套方言和本机 PG 验证限制。`0003_catalog.sql` 的旧注释“生产未部署”不应用作今日重写历史迁移的依据。

## 选项

1. 暂不落地：客户端用无图占位。无需契约/迁移，最快，但不能满足课程设置里的封面管理及跨端一致显示。
2. 推荐：`course.cover_key` 可空、平台受控存储键；API 对外给 `cover_url: string|null`，由服务端按当前可用媒资出口生成公开可访问地址。数据库不存第三方任意 URL、签名临时 URL、二进制图片；无封面恒回 `null`，客户端以占位图显示。字段可选，不作为送审或上架前置。
3. 复用 `operation_slot.image_url` 或写入 `course.intro`：无新增迁移但语义和生命周期错误，拒绝。

## 推荐方案的冻结契约和执行门槛

- 数据字典 §3.2 增 `cover_key`（text、NULL，平台自有、相对对象键），注明允许 `upstream` 与 `platform` 两类课程的授权管理者设置；`sync` 不写、不清空。封面更新须审计，上传时校验实际图片格式、大小上限、路径和对象归属，不接受可指向内网的外部 URL。文件格式和上限由 PM/PROJ 在需求里确定，未定前不开放上传。
- API §2.2 定义公开 `GET /courses` 每项、`GET /courses/{code}` 详情均带 `cover_url: string|null`；如我的课程、教师/管理员列表/详情要展示，也须逐接口白名单登记，不从数据库实体直出。管理入口建议专用 `PUT /admin/courses/{code}/cover`（受控图片上传/替换）和 `DELETE /admin/courses/{code}/cover`（清除），响应字段及尺寸、类型、错误码在契约冻结时补齐；教师是否可编辑由 PM 明确归属和审核状态，不擅自开放。图片为公开课程营销素材，URL 要公开稳定；私有课件的短时签名机制不可直接复用。对于已发布课程修改封面是否需要重新审核，PM 须在需求与对外文案治理口径给出可执行规则。
- 两套方言新增同编号、前向追加的 `ALTER TABLE course ADD COLUMN cover_key TEXT` 迁移，编号取实施时尚未使用的下一号（当前仓库最高为 0045，若未被其他任务占用可用 0046）；绝不改写 0003 或 0001~0019。字典 §8 同步新增迁移条目，0003 两套 `@deferred course` 登记新列及对应迁移号，满足现有 `audit_prd_closure.py` 的字典闭环门禁；迁移部署须另走生产 L2 审批。
- 验证：旧课程迁移后 `cover_key IS NULL` 且接口仍可用；空值/有效图片/非法格式/越界路径/非授权操作者/已删除或未发布课程；两种 source 同步前后封面不变；两套方言列一致、SQLite 全量迁移和幂等门禁、PRD 闭环脚本、公开 URL 在 Android/Web 可访问。PG 实例执行与生产回滚需环境责任人和生产审批后核实，不以静态检查代替。

代价判断：这是一次横跨需求、API 白名单、数据字典、两套前向迁移、媒资上传与服务、客户端显示和权限审计的跨层变更；既不是仅改前端占位，也无需修改已执行的历史迁移。工期与性能数字【未取到】，由 PROJ/DEV 估算与实测。
