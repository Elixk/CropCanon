# 多 Agent 写租约协同机制

## 一、租约管理 CLI

- 登记租约：`threel claim add --worker <id> --paths <path1> <path2> [--resources <res>]`
- 查询租约：`threel claim list [--json]`
- 释放租约：`threel claim release --worker <id>`

## 二、冲突排他规则

1. 路径前缀包含或重合判定为冲突。
2. 同一资源令牌只能由单一 worker 持有。
3. 租约默认有效期为 2 小时，超时后标记为 stale，不再阻塞新租约。
