param(
    [int]$Port = 50052
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$Py = Join-Path $Root "ml\yolo-inference\.venv-dml\Scripts\python.exe"
$Server = Join-Path $Root "ml\yolo-inference\server.py"
$Manifest = Join-Path $Root "deploy\models.dml.json"
$WorkDir = Join-Path $Root "ml\yolo-inference"
$LogDir = Join-Path $Root "_diag"

if (-not (Test-Path $Py)) {
    throw "未找到 DirectML Python 虚拟环境：$Py。请先创建 ml/yolo-inference/.venv-dml 并安装 onnxruntime-directml。"
}

$existing = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue
if ($existing) {
    Write-Host "GPU 推理服务已在端口 $Port 监听 (PID=$($existing[0].OwningProcess))，跳过重复启动。"
    exit 0
}

New-Item -ItemType Directory -Force -Path $LogDir | Out-Null

$env:MODEL_MANIFEST = $Manifest
$env:GRPC_ADDRESS = "0.0.0.0:$Port"
$env:PYTHONUNBUFFERED = "1"
$env:MAX_LOADED_MODELS = "4"
$env:GRPC_WORKERS = "8"

$p = Start-Process -FilePath $Py `
    -ArgumentList "`"$Server`"" `
    -WorkingDirectory $WorkDir `
    -WindowStyle Hidden `
    -RedirectStandardOutput (Join-Path $LogDir "yolo-gpu.out.log") `
    -RedirectStandardError (Join-Path $LogDir "yolo-gpu.err.log") `
    -PassThru

Start-Sleep -Seconds 2
if ($p.HasExited) {
    Get-Content (Join-Path $LogDir "yolo-gpu.err.log") -Tail 40
    throw "GPU 推理服务启动失败，退出码 $($p.ExitCode)"
}

Write-Host "GPU 推理服务已启动 (PID=$($p.Id))，监听 0.0.0.0:$Port，清单 $Manifest"
