#!/bin/bash

mkdir -p test_videos

echo "Generating test video clips..."

for i in $(seq 0 4); do
    timestamp=$(date -v-${i}M +%Y%m%d_%H%M00)
    ffmpeg -y -f lavfi -i testsrc=size=640x480:rate=30:duration=5 \
           -f lavfi -i sine=frequency=1000:duration=5 \
           -c:v libx264 -c:a aac \
           -shortest \
           "test_videos/${timestamp}.mp4" 2>/dev/null
    echo "Created: ${timestamp}.mp4"
done

echo "Done! Test videos in ./test_videos"
