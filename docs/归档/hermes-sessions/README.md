# Hermes 会话归档（飞书群对话）

> 归档时间：2026-12-26
> 来源：本机 Hermes 实例（`C:\Users\ldl\AppData\Local\hermes`，v0.21.5+5025），
> 导出命令：`hermes sessions export <dir> --session-id <id> --format md --yes`
> 归档原因：这两个会话创建于 2026-10，system prompt（SOUL.md / AGENTS.md）在建会话时固化，
> 2026-12-26 修改「看板事实源」规则后它们仍带着旧规则作答，必须清掉才能让新规则生效。
> 删除前先导出入库，保留对话内容备查。

## 清单

| 文件 | 会话 ID | 群 / 场景 | 模型 | 消息数 | 工具调用 | 创建时间 |
|---|---|---|---|---|---|---|
| `20261015_004404_88109632-2.md` | `20261015_004404_88109632` | default × **Hermes-CCIT** 群（`oc_6c93e87…`） | gpt-6.1-sol | 83 | — | 2026-10-15 00:44 |
| `20261016_083306_f8e68c32-cw-tc.md` | `20261016_083306_f8e68c32` | default × **CW-TC项目群**（`oc_7164cbbd…`） | gpt-6.1-sol | 89 | 53 | 2026-10-16 08:33 |

- `manifest.jsonl`：导出器自动生成的清单，含每个文件的 SHA-256（校验用）。
- 文件名保持导出器默认命名（`<会话ID>-<标题>`），以便 `hermes sessions import` 可原样回灌。

## 同日一并处理的另一个会话（未在此归档）

`20261015_224042_af650d5f`（pm × Hermes-CCIT 群）在修复过程中已直接删除，未先导出 ——
它只有 16 条消息，内容是「看板几张卡」的两次错误作答与排查问答，结论已写入
`docs/CCIT-Hermes版OPC架构自动运行验证-20261226.md` §九、§十。

## 恢复方式

```bash
# 查看归档清单
hermes sessions import --help
# 如需回灌某个会话（一般不需要，仅作留档）
hermes sessions import "docs/归档/hermes-sessions/20261016_083306_f8e68c32-cw-tc.md"
```
