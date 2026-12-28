# 动态 Workflow 监控平台

设计完整的管理端 + 运行时项目（非 demo）。用开源项目二次开发：

| 开源 | 用途 | 许可证 |
| --- | --- | --- |
| [RuleGo](https://github.com/rulego/rulego) | 嵌入式规则链引擎；已发布 workflow 编译为规则链；阈值/ROI/告警门控为自定义组件 | Apache-2.0 |
| Vue 3 + Vite + TypeScript | 自有前端管理平台 | MIT |
| [Vue Flow](https://github.com/bcakmakoglu/vue-flow) | Workflow 拖拽编排画布 | MIT |
| go-kratos/kratos v2.8.4 | HTTP 服务启动（对齐 inspection） | MIT |
| PostgreSQL / Redis | 业务库 / 运行状态 | — |

**未采用**：RuleGo-Server（许可证有附加条件）、RuleGo-Editor（源码付费）。

## 已实现（我方）

- P1 前端：算法/设备/模型/编排画布/**结构化节点参数**/技能插入/发布/运行实例
- P2–P5 注册与编排发布（含版本快照）
- P6 运行时接口（标签、ROI 开/关、范围、切换；**不含阈值**）
- P7 多实例调度；**逐帧执行走 RuleGo 规则链**
- N4/N5/N10 作为 RuleGo 自定义组件按连线顺序执行
- PostgreSQL 业务存储 + Redis 运行状态（local/memory 仅开发回退）

## 仅留对接接口（Kimi）

见 [对接约定](docs/对接约定.md) 与 `backend/pkg/ports/kimi.go`：P8/P9/P10/P11/P12/P14。

## 目录摘要

```text
workflow-monitor-platform/
  docs/
  assets/
  backend/
    pkg/{domain,roi,alarm,engine,storage,ports,httpserver}
    services/workflow-admin/{cmd,internal/{conf,data,biz,service,server},configs}
    services/workflow-runtime/{cmd,internal/...,configs}
    api/openapi/schema.sql
  frontend/
  deploy/                 Dockerfile.*  nginx.conf
  scripts/migrations/     001_init.sql
  docker-compose.yml
```

## 本地启动

### 开发回退（local JSON + 内存）

```bash
cd backend
go test ./...
go run ./services/workflow-admin/cmd -addr :8081 -driver local -data-dir ../data/admin-store
go run ./services/workflow-runtime/cmd -addr :8082 -driver local -runtime-state memory -data-dir ../data/admin-store

cd frontend && npm install && npm run dev
```

### PostgreSQL + Redis

```bash
# 需本机或 docker-compose 提供 PG/Redis
export POSTGRES_DSN='postgres://workflow:workflow@127.0.0.1:5432/workflow?sslmode=disable'
export REDIS_ADDR=127.0.0.1:6379
go run ./services/workflow-admin/cmd -driver postgres -postgres-dsn "$POSTGRES_DSN"
go run ./services/workflow-runtime/cmd -driver postgres -runtime-state redis -redis-addr "$REDIS_ADDR" -postgres-dsn "$POSTGRES_DSN"
```

### Docker Compose

```bash
docker compose up --build
```

## 核心规则

- 动态阈值只在 workflow 节点参数中；外部接口不改阈值
- 只有 ROI 或监控范围打开且命中才告警
- 摄像头 ROI 可固定；无人机开框/关框
- 映射失败不识别不告警
- 运行实例使用启动时的已发布版本快照；编辑草稿不覆盖已发布版本

## 文档

- [设计说明](docs/设计说明.md)
- [模块拆分](docs/模块拆分.md)
- [接口文档](docs/接口文档.md)
- [数据库设计](docs/数据库设计.md)
- [对接约定](docs/对接约定.md)
