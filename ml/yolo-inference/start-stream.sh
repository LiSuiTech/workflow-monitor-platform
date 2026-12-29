#!/bin/bash
set -euo pipefail
LOGDIR="/Volumes/扩展盘/docker/ml/yolo-inference/logs"
mkdir -p "$LOGDIR"
if pgrep -f "rtsp://127.0.0.1:8554/people" >/dev/null 2>&1; then
  echo "stream publisher already running"
  exit 0
fi
nohup ffmpeg -hide_banner -loglevel warning -re -stream_loop -1 -i "/Volumes/扩展盘/docker/testdata/videos/people-detection.mp4" -an -c:v libx264 -preset veryfast -tune zerolatency -pix_fmt yuv420p -f rtsp -rtsp_transport tcp rtsp://127.0.0.1:8554/people > "$LOGDIR/ffmpeg-push.log" 2>&1 &
echo $! > "$LOGDIR/ffmpeg-push.pid"
echo "publisher pid $(cat "$LOGDIR/ffmpeg-push.pid")"
