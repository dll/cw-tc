# 新增上游课程：03-CPP 接入记录

> 日期：2026-12-26
> 课程：《C++ 插件框架演进之旅》（目录 `AI化教学创新03-CPP`）
> 路径：**上游同步**（`source='upstream'`），非平台 ZIP 导入

## 一、这门前课是什么

| 项 | 值 |
|---|---|
| 课程码 | `03-CPP`（= `课程总览.json` 的 `id`） |
| 类型 | 讲次制 |
| 讲次 | 15 讲（`01_你好世界` … `15_综合篇`） |
| 题库 | 223 题 / 1176 分（L1 158、L2 45、L3 20；可自动判分 130 题） |
| 判分器 | 有（`测试题集/_grade.py`） |
| 证书 | 前缀 `CW-CPP`，三级证书名齐备，模板 PDF 5 份 |
| 主案例 | ATM 账务系统，从「写在 main 里」一路演到「插件框架」 |

课程自带 README、知识图谱总览、思考题册/解答册 PDF、逐讲源码与运行示例，**内容侧不需要改动**，
只是此前没进 `课程总览.json`，所以网站同步不到它。

## 二、改了什么（内容侧，在 `E:\2026-2027\2026-2027-1\AI化教学创新`）

| 文件 | 改动 |
|---|---|
| `tools/_make_overview.py` | ① `COURSES` 从硬编码 8 门补齐为 18 门（原清单漏了 09-MAD…23-OPC，重跑会把它们从总览里**删掉**）；② 新增 `--add <课程码>` 增量模式；③ 代码文件统计补 `.cpp/.hpp` |
| `课程总览.json` | 新增 `03-CPP` 条目（17 → 18 门，其余课程数字**未动**） |
| `课程总览.md` | 与 JSON 对齐（此前 md 只列了 8 门，缺 09-MAD…23-OPC，本次补全） |

增量命令（推荐，避免全量刷新其他课程数字）：

```bash
cd "E:/2026-2027/2026-2027-1/AI化教学创新"
python tools/_make_overview.py --add 03-CPP
```

> **坑**：直接跑无参数的 `_make_overview.py` 是全量重扫。实测同一份内容，
> 03-CF 的视频数会从 29 变 377、11-OO 代码文件从 1097 变 48 —— 因为新旧统计口径对
> `_work/`、`node_modules`、`openclaw-src` 的排除不一致。线上数字会被整批改写，故本次只用 `--add`。

## 三、改了什么（cw-tc 侧）

| 文件 | 改动 |
|---|---|
| `docs/课程导入-v1.md` | 新增 §7「新增一门上游课程（实操 03-CPP）」，写明目录规范、`--add` 用法、sync 命令与课程码口径 |

代码侧**无需改动**：`internal/sync/sync.go` 已支持任意 `NN_讲名` 目录、`测试题集/题库.json`、
`课程总览.json` 的 `type/lectures/testbank`；`cmd/sync` 默认源目录就是 `AI化教学创新`。

## 四、验证

用一次性 sqlite 空库跑同步（迁移自动建表，不碰生产库），核对：

实测（一次性 sqlite 空库，`--source E:/2026-2027/2026-2027-1/AI化教学创新`，**已跑完**）：

```
同步完成：上游课程 17 门，讲次 245 讲，题目 2502 题。
```

| 断言 | 实测值 |
|---|---|
| 课程数 | **17 门**（总览 18 条 − `01-4C` 跳过项 = 17；与 `cmd/sync` 的 `exists/type` 过滤一致） |
| `03-CPP` 元数据 | `course_code=03-CPP`、`status=published`、`source=upstream`、`lecture_count=15` |
| `03-CPP` 讲次 | **15**，`01 你好世界 / 02 控制结构 / 03 函数封装 … 14 完整项目 / 15 综合篇`，`origin=upstream` |
| `03-CPP` 题目 | **223**：单选 60、填空 40、判断 30、代码阅读 24、简答 15、计算 15、名词解释 13、系统设计 7、对比分析 6、故障归因 5、综合论证 4、选型评审 4 |
| `03-CPP` 资源 | **1027** 行（code 398 / video 279 / audio 276 / markdown 58 / slide 16） |
| 其他课程 | 16 门全部保留，`03-CF` 与 `03-CPP` 并列不冲突（同号 03，各自 15 讲） |

**两个已知问题（本次未改代码）**：

1. **`asset` 数量虚高**：`syncAssets` 走 `filepath.WalkDir`，不排除视频流水线中间目录，
   于是 `video/_work/`（分片 mp4）与 `video/audio_tts/`（配音片段）都被当成资源入库 ——
   03-CPP 真实只有 5 个 `讲解.mp4`，入库却有 279 条 video。建议在 WalkDir 中跳过
   `_work` / `audio_tts` / `segments` / `node_modules` / `openclaw-src`（与 `_make_overview.py` 同口径）。
2. **全量同步慢**：`asset` 逐文件 `INSERT`（本次 6 万行、约 25 分钟）。生产同步要预留窗口，
   或把 asset 写入包进单事务/批量提交。

## 五、生产库（已完成，2026-12-26 18:28）

生产是**腾讯云 CVM `129.211.223.113`**（`ubuntu`，`/opt/cw-tc`，PostgreSQL 15 容器 `cwtc-staging-pg`，`127.0.0.1:5433/cw_tc`），
内容根 `/opt/cw-tc/shared/content`。已执行：

| 步骤 | 结果 |
|---|---|
| 打包（排除 `video/_work`、`audio_tts`、`*.exe/.o/.a/.dll`） | 389 个文件 / 929 MiB（原始 3.0 GB，中间产物 2.0 GB 未上传） |
| 上传解包 | `/opt/cw-tc/shared/content/AI化教学创新03-CPP`，930 M，16 个 mp4 |
| 总览 | 服务器版 `课程总览.json` 备份为 `.bak-20261226`，并入 `03-CPP`（9 → 10 条） |
| 库备份 | `/opt/cw-tc/backups/cw_tc-20261226-pre-cpp.dump`（2.2 M，`pg_dump -Fc`） |
| 同步工具 | 交叉编译 linux/amd64 → `/opt/cw-tc/shared/bin/cwtc-sync` |
| 同步 | `同步完成：上游课程 9 门，讲次 130 讲，题目 1529 题。`（原 8 门/115 讲/1306 题） |

**线上实测**（`127.0.0.1:8071`）：

- `GET /api/v1/courses` 里出现 `03-CPP`：`name=C++ 插件框架演进之旅`、`lecture_count=15`、`line=main`、`price_cents=5000`；
- `GET /api/v1/courses/03-CPP/lectures` 返回 15 讲（`01 你好世界` … `15 综合篇`）；
- 库内：讲次 15、题目 223、资源 204（code 114 / markdown 58 / slide 16 / video 16）。

**仍是空的三个展示字段**（上游同步不写，需后台或改库）：

| 字段 | 现状 | 影响 |
|---|---|---|
| `major_id` / `major_name` | `null` | 列表里按专业分组时可能落到"未分专业" |
| `free_preview_lectures` | `0` | 没有任何试听讲 |
| `intro` | `null` | 课程详情没有简介 |

> 复现命令（以后补课照这个走）：打包 → 解包到 `shared/content` → `--add` 更新总览 → `cwtc-sync --driver postgres --dsn "$CWTC_DB_DSN" --source /opt/cw-tc/shared/content`。
