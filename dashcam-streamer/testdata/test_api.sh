#!/bin/bash

BASE_URL="http://localhost:8080"

echo "=== Dashcam Streamer API Test ==="
echo

echo "1. Health Check"
curl -s "${BASE_URL}/api/health" | python3 -m json.tool 2>/dev/null || curl -s "${BASE_URL}/api/health"
echo

echo "2. List Clips (last 24h)"
curl -s "${BASE_URL}/api/clips" | python3 -m json.tool 2>/dev/null || curl -s "${BASE_URL}/api/clips"
echo

echo "3. Latest Clip"
curl -s "${BASE_URL}/api/clips/latest" | python3 -m json.tool 2>/dev/null || curl -s "${BASE_URL}/api/clips/latest"
echo

START_TIME=$(date -v-5M +%s)
END_TIME=$(date +%s)

echo "4. Stream Video (time range)"
echo "   URL: ${BASE_URL}/api/stream?start=${START_TIME}&end=${END_TIME}"
echo

echo "5. HLS Playlist"
echo "   URL: ${BASE_URL}/api/stream.m3u8?start=${START_TIME}&end=${END_TIME}"
curl -s "${BASE_URL}/api/stream.m3u8?start=${START_TIME}&end=${END_TIME}"
echo

echo "=== Done ==="
