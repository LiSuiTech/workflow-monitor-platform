# Training Worker (`training_worker.py`)

基于 Python 标准库 `http.server.ThreadingHTTPServer` 的宿主机微调服务，通过子进程调用 `train_runner.py` 执行 Ultralytics YOLO 微调训练。训练完成后可导出 ONNX 并原子更新推理服务的 `models.json`（推理服务监听 manifest mtime 自动热加载，无需重启）。

## 启动与停止

在 Mac mini 宿主机上执行（无需手动激活 venv）：

```bash
./ml/training-service/start.sh
```

默认监听 `0.0.0.0:50052`。日志位于 `<TRAINING_JOBS_DIR>/logs/worker.log`，PID 位于同目录 `worker.pid`。

平台容器内的 `workflow-admin` 通过环境变量访问它：

- `TRAINING_WORKER_URL=http://host.docker.internal:50052`
- `TRAINING_INFER_ENDPOINT=host.docker.internal:50051`（发布入库时写入模型的 `local_endpoint`）

前端入口：侧边栏「模型微调」（`/training`），默认进入「自动化微调流水线」标签（手动训练在第二标签）。

## Mac 宿主机 MPS 加速桥（`host_mps_bridge.py`）

Mac 的 Docker 不支持 Metal（MPS）直通，容器内 `device=cpu` 训练大图集约 20 分钟/轮，纯 CPU 只适合小样本或普通 Linux 服务器。在 Mac 上想让容器内的训练 Worker 也能用苹果 GPU：

1. 宿主机启动桥（使用宿主机含 ultralytics/MPS 的 venv）：
   ```bash
   ./ml/training-service/start-host-bridge.sh   # 监听 50053，自带 PID/日志管理
   ```
2. Docker Compose 给 `training-worker` 配置 `HOST_MPS_BRIDGE_URL=http://host.docker.internal:50053` 和 `extra_hosts: ["host.docker.internal:host-gateway"]`。
3. 提交任务 `device="mps"` 时，容器 Worker 把进程启动/停止委托给桥，桥在宿主机用 MPS 运行 `train_runner.py`；两边共享同一个 `training-jobs` 目录，进度、日志、`best.pt` 对页面透明。桥进程在宿主机上，即使重启 `training-worker` 容器也不会杀掉正在训练的任务。
4. `train_runner.py` 每 2 秒写一次批级进度到 `progress.json`，第一轮训练中进度条和已用时间也会实时前进。

## 推理加速说明（`deploy/Dockerfile.yolo`）

- Linux 容器内 ONNX Runtime 用 CPU provider（Mac CoreML 不进容器）。默认 `intra_op_num_threads=1` 太慢，Compose 给 `yolo-inference` 配置了 `ORT_INTRA_OP_THREADS: "4"`，并设置 `YOLO_MIN_CONFIDENCE: "0.2"`（候选下限低一些，最终由工作流节点阈值过滤）。
- `registry.py` 的 `reload_specs` 会在模型 `path` / `version` / `input_width` / `labels` 变化时淘汰旧 ONNX 会话，因此覆盖更新已有模型或切换导出分辨率后无需重启推理容器。

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `TRAINING_HTTP_ADDR` | `0.0.0.0:50052` | 监听地址 `host:port` |
| `TRAINING_DATASETS_DIR` | `/Volumes/扩展盘/docker/datasets` | 数据集根目录 |
| `TRAINING_JOBS_DIR` | `/Volumes/扩展盘/docker/ml/training-jobs` | 训练任务目录根 |
| `TRAINING_WEIGHTS_DIR` | `/Volumes/扩展盘/docker/ml/yolo-inference/models` | 基础权重目录 |
| `TRAINING_PYTHON` | `sys.executable` | 运行 `train_runner.py` 的 Python 路径（需已安装 `ultralytics`） |
| `INFERENCE_MODEL_MANIFEST` | `/Volumes/扩展盘/docker/ml/yolo-inference/models.json` | 推理模型 manifest 路径 |

## 核心能力

- **FIFO 任务队列**：同时只运行一个训练进程（MPS 串行防显存溢出），新任务进入 `queued` 队列按创建时间依次自动执行，支持取消排队和停止运行中任务；Worker 重启会自动接管仍在存活的孤儿训练进程，不会重复拉起。
- **基础权重**：支持预训练权重（`yolo11n.pt` / `yolo11s.pt` / `yolo11m.pt`）、自定义绝对路径、历史微调任务的 `best.pt`（继续训练）以及 Ultralytics 模型名（自动下载）。
- **超参扩展**：`params.overrides` 字典透传给 Ultralytics `model.train(**overrides)`（受保护的路径/数据键除外），支持任意学习率、冻结层 `freeze`、增强强度等参数。
- **数据集来源**：
  1. 内置公开数据集（VisDrone2019 转换的 6 类全量与快速子集，目录内自动标注来源说明）。
  2. 用户上传 YOLO 格式 ZIP（`POST /api/v1/datasets/import`）。
  3. 注册宿主机已有 `data.yaml` 路径（`POST /api/v1/datasets/register`）。
  4. 平台历史告警样本导出（由 `workflow-admin` 提取原始无框抓拍图与 `Detections` 标注框，调用 `/api/v1/datasets/create-from-samples` 生成标准 85%/15% 划分的数据集）。
- **数据集透明化**：`GET /api/v1/datasets` 返回 `origin`、`origin_desc`、`extra_note`、`label_file_count`；`GET /api/v1/datasets/samples?id=...` 返回均匀抽样的缩略图 base64、标注框（0~1 中心点归一化）和各类别框数量分布。
- **任意类别标签映射**：模型的英文类别名在发布时注册进 `models.json` 的 `labels`；模型库条目 `label_mapping`（英文类别 → 平台中文标签）由运行时 `GRPCInferService` 双向转换（请求标签反解为英文模型类别、返回英文标签映射回平台中文标签），自定义新类别无需改动推理脚本代码即可识别。

## 单元测试

```bash
cd ml/training-service
PYTHONDONTWRITEBYTECODE=1 /Volumes/扩展盘/docker/ml/yolo-inference/.venv/bin/python -m unittest test_training_worker.py -v
```
