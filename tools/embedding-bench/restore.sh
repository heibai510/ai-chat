#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")"
docker compose -f ../../ai-chat-stack/compose.yaml up -d --force-recreate --no-deps --no-build --wait --wait-timeout 100 embedding-service
curl -fsS http://127.0.0.1:8000/health
echo
docker exec ai-chat-local-embedding-service-1 sha256sum /app/app.py
sha256sum ../../embedding-service/app.py
