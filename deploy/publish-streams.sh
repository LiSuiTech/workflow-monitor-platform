#!/bin/sh
set -eu
MEDIAMTX_HOST="${MEDIAMTX_HOST:-mediamtx}"
VIDEOS="/videos"

publish() {
  name="$1"
  file="$2"
  echo "publish $name <- $file"
  while true; do
    ffmpeg -hide_banner -loglevel warning -re -stream_loop -1 -i "$file" \
      -map 0:v:0 -an -c:v copy -f rtsp -rtsp_transport tcp \
      "rtsp://${MEDIAMTX_HOST}:8554/${name}" || true
    echo "restart $name in 2s"
    sleep 2
  done
}

publish drone-building-road "$VIDEOS/drone-local/drone-a-building-road-1080p-h264.mp4" &
publish drone-intersection "$VIDEOS/drone-local/drone-b-intersection-1080p-h264.mp4" &
publish motor "$VIDEOS/car-detection.mp4" &
publish people "$VIDEOS/people-detection.mp4" &
publish traffic "$VIDEOS/person-bicycle-car-detection.mp4" &
wait
