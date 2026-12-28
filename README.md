# Workflow Monitor Platform

English | [简体中文](./README.zh-CN.md)

**Workflow Monitor Platform** is a full-stack visual workflow orchestration and real-time monitoring platform for **video inspection (drones & cameras)** and **server observability (Prometheus metrics)**.

It separates generic workflow definitions from concrete devices via an intermediate binding table (`workflow_bindings`), allowing a single workflow to be reused across multiple devices of the same type as a managed group.

## Key Features

- **Fullscreen Visual Workflow Editor**
  - Clean full-viewport dot-grid canvas built with Vue 3 and Vue Flow.
  - Dual node-entry experience: a 4-tab collapsible component library (`Input` / `Inference` / `Post-processing` / `Output`) on the left, plus quick search-and-chain drawers from node `+` handles.
  - Color-coded typed ports distinguishing raw video/metric streams from structured detection results.
  - Floating node parameter drawer with common settings on top and collapsible **Advanced Settings**.
- **Version Management**
  - Save named configuration versions without overwriting historical snapshots.
  - View version history, switch back to any previous version, rename, or remove unused versions with active-version protection.
- **Inference & Detection**
  - **Video flows**: Object detection, VLM open-vocabulary prompt detection, image classification, segmentation, and OCR, backed by the Algorithm Registry and Model Library with per-node model override and per-label dynamic thresholds.
  - **Server flows**: Prometheus metric collection and rule evaluation with configurable direction (`above` / `below` threshold), raw metric thresholds, and consecutive hit counts.
- **Executable Post-Processing & Filtering (RuleGo)**
  - **Condition filtering**: ROI region filtering (fixed ROI for cameras, external runtime open/close ROI box for drones, with test image upload & annotation), VLM secondary verification (`vlm_verify`) to reduce false positives, category/confidence filter, target duration/loitering filter, target IoU overlap filter, and regex text filter.
  - **Counting & data/image processing**: Region count statistics (`count_stat`), ROI image cropping (`roi_crop`), and Python post-processing (`python_post`).
- **Dual Output & Strict Alarm Governance**
  - **Event Reporting**: Push alarm events with image/video evidence to registered push targets, with per-node alarm cooldown suppression.
  - **Annotated Video Streaming**: Overlay bounding boxes and push encoded live streams.
  - **Scope-gated alarms**: Alarms only fire when the ROI (video) or Monitoring Scope (server) is open and matched.
- **Unified Resource Management**
  - Device registration with a main `devices` table, type-specific subtype tables (camera, drone, server, extensible to unmanned vehicles), and channel management.
  - Algorithm Registry, Model Library, Push Target Registry, and Runtime Instance Control (labels, ROI/scope toggle, hot workflow/algorithm/model switching).

## Tech Stack

| Component | Technology | License |
| --- | --- | --- |
| Rule Engine | [RuleGo](https://github.com/rulego/rulego) v0.30.0 (embedded custom components) | Apache-2.0 |
| Backend Services | [Kratos](https://github.com/go-kratos/kratos) v2.8.4 (Go 1.22) | MIT |
| Frontend | Vue 3 + Vite + TypeScript + [Vue Flow](https://github.com/bcakmakoglu/vue-flow) | MIT |
| Storage & State | PostgreSQL (business data), Redis (runtime state), MinIO (media evidence) | — |

## Project Structure

```text
workflow-monitor-platform/
├── backend/
│   ├── pkg/
│   │   ├── domain/          # Core domain models & node parameter schemas
│   │   ├── engine/          # RuleGo bridge, runner & custom post-processing nodes
│   │   ├── roi/             # ROI geometry & coordinate mapping
│   │   ├── alarm/           # Alarm cooldown & suppression
│   │   ├── storage/         # PostgreSQL, Redis & local fallback stores
│   │   ├── adapters/        # Prometheus & external runtime adapters
│   │   └── httpserver/      # Shared HTTP middleware & helpers
│   ├── services/
│   │   ├── workflow-admin/  # Management API (workflows, versions, devices, algorithms, models)
│   │   └── workflow-runtime/# Multi-instance scheduler & RuleGo execution engine
│   └── api/openapi/         # OpenAPI & SQL schema
├── frontend/                # Vue 3 + Vue Flow web console
├── deploy/                  # Dockerfiles & Nginx config
├── scripts/migrations/      # Database migrations
├── docs/                    # Architecture, API & database docs
└── docker-compose.yml
```

## Quick Start

### Docker Compose (Recommended)

```bash
docker compose up -d --build
```

Default local endpoints:
- **Web Console**: `http://127.0.0.1:5173`
- **Admin API**: `http://127.0.0.1:8081`
- **Runtime API**: `http://127.0.0.1:8082`

### Run Backend & Frontend Locally

#### With PostgreSQL + Redis

```bash
export POSTGRES_DSN='postgres://workflow:workflow@127.0.0.1:5432/workflow?sslmode=disable'
export REDIS_ADDR='127.0.0.1:6379'

cd backend
go run ./services/workflow-admin/cmd -driver postgres -postgres-dsn "$POSTGRES_DSN"
go run ./services/workflow-runtime/cmd -driver postgres -runtime-state redis -redis-addr "$REDIS_ADDR" -postgres-dsn "$POSTGRES_DSN"

cd ../frontend
npm install && npm run dev
```

#### Local Fallback Mode (JSON + In-Memory, No External DB Required)

```bash
cd backend
go run ./services/workflow-admin/cmd -addr :8081 -driver local -data-dir ../data/admin-store
go run ./services/workflow-runtime/cmd -addr :8082 -driver local -runtime-state memory -data-dir ../data/admin-store

cd ../frontend
npm install && npm run dev
```

## Core Design Rules

- **Thresholds live in the workflow**: Dynamic thresholds and detection rules are configured on workflow nodes, not mutated ad-hoc through external runtime endpoints.
- **Scope-gated alerting**: Video alarms require an active ROI; server alarms require an open Monitoring Scope.
- **Immutable runtime snapshots**: Running instances execute the published workflow snapshot captured at startup; draft edits never overwrite published versions.
- **Generic workflows + device bindings**: Workflows are reusable templates bound to one or more same-type devices via `workflow_bindings`.

## Documentation

- [Architecture & Design (CN)](docs/设计说明.md)
- [API Reference (CN)](docs/接口文档.md)
- [Database Schema (CN)](docs/数据库设计.md)
