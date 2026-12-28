# Workflow 监控平台（Workflow Monitor Platform）

[English](./README.md) | 简体中文

**Workflow 监控平台**是一套面向**视频巡检（无人机 / 摄像头）**与**服务器监控（Prometheus 指标）**的可视化工作流编排与实时运行平台。

平台采用「**通用 Workflow + 中间表绑定设备组合（`workflow_bindings`）**」设计：一条流程可按设备类型绑定多台同类型设备并独立调度运行，兼顾编排复用与多场景扩展。

## 核心能力

- **全屏可视化编排画布**
  - 基于 Vue 3 + Vue Flow 构建全屏点阵画布，节点卡片精简为三层信息（组件名称、参数概要、分类标签），不暴露内部技术字段。
  - 双入口添加节点：左侧四页签可折叠组件库（`输入` / `推理` / `后处理` / `输出`），以及节点右侧 `+` 快捷搜索串联抽屉。
  - 分色类型化端口，直观区分原始视频/指标流与结构化检测结果。
  - 右侧浮动参数抽屉，常用参数置顶、次要参数收进可折叠的「高级配置」。
- **配置版本管理**
  - 支持命名「保存版本」，不覆盖历史版本快照。
  - 支持在版本管理弹窗中查看历史版本、一键切换回滚、重命名及删除未使用版本（当前使用版本受保护）。
- **多场景推理与指标检测**
  - **视频流程**：支持目标检测、视觉大模型开放提示词检测、图像分类、目标分割、通用文字识别（OCR）等推理范式，联动算法注册与模型库，支持节点级模型覆盖与按标签动态阈值。
  - **服务器流程**：通过 Prometheus 采集服务器指标，按采集项独立配置判断方向（高于 / 低于阈值算异常）、原值阈值与连续触发次数。
- **内置可执行后处理与规则过滤（RuleGo）**
  - **条件过滤**：ROI 区域过滤（摄像头支持固定 ROI、无人机支持外部接口动态开框/关框，内置测试图上传与画框标注）、VLM 视觉大模型二次复判（`vlm_verify`，压低小模型误报）、类别与置信度过滤、目标持续时间/滞留过滤、目标框 IoU 重叠过滤、正则文本过滤。
  - **计数与图像/数据处理**：区域计数统计（`count_stat`）、ROI 区域裁剪（`roi_crop`）、Python 后处理（`python_post`）。
- **双路输出与严格告警治理**
  - **事件上报**：将告警事件及图片/视频证据推送到已登记的推送地址，内置告警冷却去重。
  - **视频编码推流**：叠加检测框并输出标注直播流。
  - **范围门控**：仅在 ROI（视频）或监控范围（服务器）打开且命中条件时触发告警。
- **资源注册与运行时管理**
  - 设备注册采用主表 `devices` + 分类型子表（摄像头、无人机、服务器，预留无人车扩展）及通道管理。
  - 统一管理算法库、模型库、推送地址库及运行实例（支持运行时调整标签、开关 ROI/监控范围、热切换流程/算法/模型）。

## 技术栈

| 模块 | 技术选型 | 许可证 |
| --- | --- | --- |
| 规则引擎 | [RuleGo](https://github.com/rulego/rulego) v0.30.0（嵌入式自定义组件） | Apache-2.0 |
| 后端服务 | [Kratos](https://github.com/go-kratos/kratos) v2.8.4（Go 1.22） | MIT |
| 前端控制台 | Vue 3 + Vite + TypeScript + [Vue Flow](https://github.com/bcakmakoglu/vue-flow) | MIT |
| 存储与状态 | PostgreSQL（业务库）、Redis（运行态）、MinIO（媒体证据） | — |

## 目录结构

```text
workflow-monitor-platform/
├── backend/
│   ├── pkg/
│   │   ├── domain/          # 核心领域模型与节点参数结构
│   │   ├── engine/          # RuleGo 桥接、执行器与自定义后处理节点
│   │   ├── roi/             # ROI 几何计算与坐标映射
│   │   ├── alarm/           # 告警冷却与防抖抑制
│   │   ├── storage/         # PostgreSQL、Redis 与本地回退存储
│   │   ├── adapters/        # Prometheus 及外部运行适配器
│   │   └── httpserver/      # 通用 HTTP 中间件与工具
│   ├── services/
│   │   ├── workflow-admin/  # 管理端服务（流程、版本、设备、算法、模型）
│   │   └── workflow-runtime/# 运行时服务（多实例调度与 RuleGo 规则链执行）
│   └── api/openapi/         # OpenAPI 与数据库 Schema
├── frontend/                # Vue 3 + Vue Flow 管理端前端
├── deploy/                  # Dockerfile 与 Nginx 配置
├── scripts/migrations/      # 数据库迁移脚本
├── docs/                    # 架构设计、接口与数据库文档
└── docker-compose.yml
```

## 快速启动

### Docker Compose（推荐）

```bash
docker compose up -d --build
```

默认本地访问端口：
- **前端控制台**：`http://127.0.0.1:5173`
- **管理端接口**：`http://127.0.0.1:8081`
- **运行时接口**：`http://127.0.0.1:8082`

### 本地开发启动

#### 使用 PostgreSQL + Redis

```bash
export POSTGRES_DSN='postgres://workflow:workflow@127.0.0.1:5432/workflow?sslmode=disable'
export REDIS_ADDR='127.0.0.1:6379'

cd backend
go run ./services/workflow-admin/cmd -driver postgres -postgres-dsn "$POSTGRES_DSN"
go run ./services/workflow-runtime/cmd -driver postgres -runtime-state redis -redis-addr "$REDIS_ADDR" -postgres-dsn "$POSTGRES_DSN"

cd ../frontend
npm install && npm run dev
```

#### 本地轻量回退模式（JSON 文件 + 内存，无需外部数据库）

```bash
cd backend
go run ./services/workflow-admin/cmd -addr :8081 -driver local -data-dir ../data/admin-store
go run ./services/workflow-runtime/cmd -addr :8082 -driver local -runtime-state memory -data-dir ../data/admin-store

cd ../frontend
npm install && npm run dev
```

## 核心设计原则

- **阈值留在 Workflow 内**：动态阈值和判断规则统一在流程节点参数中配置，外部运行接口不直接改阈值。
- **范围打开才告警**：视频流程仅在 ROI 打开且命中时告警，服务器流程仅在监控范围打开且命中时告警。
- **运行快照不可变**：运行实例执行启动时锁定的已发布版本快照，编辑草稿不影响线上运行版本。
- **通用流程 + 设备绑定**：Workflow 与设备解耦，通过 `workflow_bindings` 灵活组合多台同类型设备。

## 相关文档

- [设计说明](docs/设计说明.md)
- [接口文档](docs/接口文档.md)
- [数据库设计](docs/数据库设计.md)
